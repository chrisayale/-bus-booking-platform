package whatsapp

import (
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"go.mau.fi/whatsmeow/types"
)

// The controller counter: after a PIN, an agent finds a booking by reference, phone,
// name or QR code, then takes the cash and boards the passengers. An agent only ever
// sees the bookings of their own agencies.

type controllerAgent struct {
	UserID   string
	Name     string
	Agencies []Agency
}

func (a *controllerAgent) agencyIDs() pq.StringArray {
	ids := pq.StringArray{}
	for _, agency := range a.Agencies {
		ids = append(ids, agency.ID)
	}
	return ids
}

const (
	maxPINFailures = 5
	pinLockTime    = 15 * time.Minute
	maxBookings    = 10 // bookings listed for one search
)

type pinFailures struct {
	count int
	last  time.Time
}

// Kept apart from the sessions, so that typing "menu" does not give new attempts.
var pinFailuresByPhone = map[string]pinFailures{}
var pinMu sync.Mutex

func pinLocked(phone string) bool {
	pinMu.Lock()
	defer pinMu.Unlock()
	f := pinFailuresByPhone[phone]
	if time.Since(f.last) > pinLockTime {
		delete(pinFailuresByPhone, phone)
		return false
	}
	return f.count >= maxPINFailures
}

func recordPIN(phone string, accepted bool) {
	pinMu.Lock()
	defer pinMu.Unlock()
	if accepted {
		delete(pinFailuresByPhone, phone)
		return
	}
	pinFailuresByPhone[phone] = pinFailures{pinFailuresByPhone[phone].count + 1, time.Now()}
}

// findController returns the active agent or controller with this PIN. When several
// share it, only the one writing from their registered number is accepted.
func findController(sender types.JID, pin string) (*controllerAgent, error) {
	var users []struct {
		ID    string `db:"id"`
		Name  string `db:"name"`
		Phone string `db:"phone"`
	}
	if err := DB.Select(&users, `
		SELECT id, COALESCE(NULLIF(full_name, ''), email) AS name, COALESCE(phone, '') AS phone
		FROM users
		WHERE pin = $1 AND is_active AND role IN ('controller', 'agent')`, pin); err != nil {
		return nil, err
	}

	found := -1
	phone := CleanPhoneNumber(GetRealPhoneNumber(Client, sender))
	for i, u := range users {
		if u.Phone != "" && CleanPhoneNumber(u.Phone) == phone {
			found = i
		}
	}
	if found < 0 && len(users) == 1 {
		found = 0
	}
	if found < 0 {
		return nil, nil
	}

	agent := &controllerAgent{UserID: users[found].ID, Name: users[found].Name}
	err := DB.Select(&agent.Agencies, `
		SELECT o.id, o.name FROM organizations o
		WHERE o.is_active AND (
			o.id = (SELECT organization_id FROM users WHERE id = $1)
			OR o.id IN (SELECT organization_id FROM user_organizations WHERE user_id = $1))
		ORDER BY o.name`, agent.UserID)
	return agent, err
}

func enterControllerPIN(s *Session, sender types.JID, pin string) string {
	if pinLocked(sender.User) {
		return "🔒 Trop de codes incorrects. Réessayez dans 15 minutes."
	}
	agent, err := findController(sender, pin)
	if err != nil {
		log.Printf("[CONTROLLER] Vérification du PIN impossible : %v", err)
		return "❌ Vérification impossible pour le moment. Réessayez dans quelques instants."
	}
	recordPIN(sender.User, agent != nil)
	if agent == nil {
		log.Printf("[CONTROLLER] PIN refusé pour %s", sender.User)
		return "❌ Code PIN incorrect ou compte inactif. Réessayez."
	}
	if len(agent.Agencies) == 0 {
		return "❌ Votre compte n'est affecté à aucune agence active. Contactez votre responsable."
	}

	log.Printf("[CONTROLLER] Agent %s connecté depuis %s", agent.UserID, sender.User)
	s.Controller = agent
	s.Step = StepControllerSearch
	names := []string{}
	for _, agency := range agent.Agencies {
		names = append(names, agency.Name)
	}
	return fmt.Sprintf("✅ Bienvenue, %s !\n🏢 %s\n\n%s", agent.Name, strings.Join(names, ", "), getPromptForStep(s))
}

// controllerStillActive notices an account disabled while its session is open.
func controllerStillActive(s *Session) bool {
	if s.Controller == nil {
		return false
	}
	var active bool
	err := DB.Get(&active, `
		SELECT EXISTS(SELECT 1 FROM users WHERE id = $1 AND is_active AND role IN ('controller', 'agent'))`, s.Controller.UserID)
	return err == nil && active
}

func processController(s *Session, text string) string {
	if !controllerStillActive(s) {
		s.Controller = nil
		s.Step = StepControllerEnterPin
		return "🔒 Votre session est fermée.\n\n" + getPromptForStep(s)
	}

	switch s.Step {
	case StepControllerResults:
		if n, err := strconv.Atoi(text); err == nil && n >= 1 && n <= len(s.ControllerResults) {
			return showControllerBooking(s, s.ControllerResults[n-1], "")
		}
		if n, err := strconv.Atoi(text); err == nil && n <= maxBookings {
			return fmt.Sprintf("Numéro invalide. Tapez un numéro entre 1 et %d.", len(s.ControllerResults))
		}
		return searchControllerBookings(s, text)
	case StepControllerBooking:
		return processControllerBooking(s, text)
	default:
		return searchControllerBookings(s, text)
	}
}

var phoneInput = regexp.MustCompile(`^[0-9+ ().-]+$`)

func digitsOf(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, text)
}

func searchControllerBookings(s *Session, input string) string {
	agencies := s.Controller.agencyIDs()

	// A reference or a QR code names one booking, whatever its date
	var ids []string
	err := DB.Select(&ids, `
		SELECT DISTINCT b.id FROM bookings b
		JOIN tickets t ON t.booking_id = b.id
		JOIN journeys j ON j.id = t.journey_id
		WHERE j.organization_id = ANY($1) AND (UPPER(b.booking_reference) = UPPER($2) OR t.qr_token = $2)`, agencies, input)

	if err == nil && len(ids) == 0 {
		column, value := "", ""
		if digits := digitsOf(input); phoneInput.MatchString(input) {
			if len(digits) < 8 {
				return "❌ Numéro trop court. Tapez le numéro complet, par exemple 243XXXXXXXXX."
			}
			column, value = `REGEXP_REPLACE(t.passenger_phone, '\D', '', 'g')`, "%"+digits[max(0, len(digits)-9):]
		} else {
			if len([]rune(input)) < 3 {
				return "❌ Tapez au moins 3 lettres du nom."
			}
			column, value = "t.passenger_name", containing(input)
		}
		err = DB.Select(&ids, `
			SELECT b.id FROM bookings b
			JOIN tickets t ON t.booking_id = b.id
			JOIN journeys j ON j.id = t.journey_id
			WHERE j.organization_id = ANY($1) AND `+column+` ILIKE $2
			  AND t.status NOT IN ('cancelled', 'refunded') AND j.departure_date >= $3::date - 1
			GROUP BY b.id ORDER BY MIN(j.departure_date + j.departure_time), b.id LIMIT $4`,
			agencies, value, today(), maxBookings+1)
	}
	if err != nil {
		log.Printf("[CONTROLLER] Recherche impossible : %v", err)
		return "❌ Recherche impossible pour le moment. Réessayez."
	}

	switch len(ids) {
	case 0:
		s.Step = StepControllerSearch
		return "❌ Aucun billet à venir trouvé dans votre agence.\n\n" + getPromptForStep(s)
	case 1:
		return showControllerBooking(s, ids[0], "")
	}

	more := len(ids) > maxBookings
	if more {
		ids = ids[:maxBookings]
	}
	var b strings.Builder
	b.WriteString("🔎 *Plusieurs réservations trouvées* :\n\n")
	for i, id := range ids {
		booking, err := loadControllerBooking(DB, s.Controller, id)
		if err != nil {
			log.Printf("[CONTROLLER] Réservation %s illisible : %v", id, err)
			return "❌ Recherche impossible pour le moment. Réessayez."
		}
		first := booking.Tickets[0]
		b.WriteString(fmt.Sprintf("%s *%s* — %s (%d billet(s))\n   %s → %s, %s\n   %s\n\n", numberEmoji(i+1), booking.Reference,
			first.PassengerName, len(booking.Tickets), first.Origin, first.Destination, formatDateTime(first.Date, first.Time), booking.paymentLabel()))
	}
	if more {
		b.WriteString("⚠️ Il y en a d'autres : précisez votre recherche.\n\n")
	}
	b.WriteString("Tapez le numéro de la réservation, ou une nouvelle recherche.")
	s.ControllerResults = ids
	s.Step = StepControllerResults
	return b.String()
}

type controllerBooking struct {
	ID            string `db:"id"`
	Reference     string `db:"booking_reference"`
	Status        string `db:"status"`
	PaymentMethod string `db:"payment_method"`
	Tickets       []controllerTicket
}

type controllerTicket struct {
	ID             string  `db:"id"`
	SeatNumber     string  `db:"seat_number"`
	PassengerName  string  `db:"passenger_name"`
	PassengerPhone string  `db:"passenger_phone"`
	Price          float64 `db:"price"`
	Status         string  `db:"status"`
	ClassName      string  `db:"class_name"`
	Origin         string  `db:"origin"`
	Destination    string  `db:"destination"`
	Date           string  `db:"date"`
	Time           string  `db:"time"`
	JourneyStatus  string  `db:"journey_status"`
}

// loadControllerBooking reads a booking and its live tickets, within the agent's
// agencies. In a transaction it locks the booking.
func loadControllerBooking(q sqlx.Queryer, agent *controllerAgent, id string) (*controllerBooking, error) {
	query := `SELECT id, booking_reference, status, COALESCE(payment_method, '') AS payment_method FROM bookings WHERE id = $1`
	if _, ok := q.(*sqlx.Tx); ok {
		query += ` FOR UPDATE`
	}
	var b controllerBooking
	if err := sqlx.Get(q, &b, query, id); err != nil {
		return nil, err
	}
	if err := sqlx.Select(q, &b.Tickets, `
		SELECT t.id, t.seat_number, t.passenger_name, COALESCE(t.passenger_phone, '') AS passenger_phone, t.price, t.status,
			COALESCE(c.name, '') AS class_name, r.origin, r.destination,
			j.departure_date::text AS date, j.departure_time::text AS time, j.status AS journey_status
		FROM tickets t
		JOIN journeys j ON j.id = t.journey_id
		JOIN routes r ON r.id = j.route_id
		LEFT JOIN classes c ON c.id = t.class_id
		WHERE t.booking_id = $1 AND j.organization_id = ANY($2)
		ORDER BY t.status IN ('cancelled', 'refunded'), LENGTH(t.seat_number), t.seat_number`, id, agent.agencyIDs()); err != nil {
		return nil, err
	}
	if len(b.Tickets) == 0 {
		return nil, fmt.Errorf("aucun billet dans les agences de l'agent")
	}
	return &b, nil
}

func (b *controllerBooking) amount() float64 {
	total := 0.0
	for _, t := range b.Tickets {
		if t.Status != "cancelled" && t.Status != "refunded" {
			total += t.Price
		}
	}
	return total
}

func (b *controllerBooking) toBoard() []controllerTicket {
	var tickets []controllerTicket
	for _, t := range b.Tickets {
		if t.Status == "active" {
			tickets = append(tickets, t)
		}
	}
	return tickets
}

// closedReason tells why nothing can be done on this booking, or is empty.
func (b *controllerBooking) closedReason() string {
	journey := b.Tickets[0]
	switch {
	case b.Status == "cancelled" || b.Status == "refunded" || b.amount() == 0 && len(b.toBoard()) == 0:
		return "⛔ Cette réservation est annulée."
	case journey.JourneyStatus == "cancelled":
		return "⛔ Ce voyage est annulé."
	case journey.JourneyStatus == "completed" || journey.Date < yesterday():
		return "⛔ Ce voyage est terminé."
	}
	return ""
}

func (b *controllerBooking) paymentLabel() string {
	label := paymentLabel(b.Status, b.PaymentMethod, b.amount())
	if b.Status == "confirmed" && b.PaymentMethod == "" {
		label += " : vérifiez le paiement"
	}
	return label
}

func showControllerBooking(s *Session, id, notice string) string {
	b, err := loadControllerBooking(DB, s.Controller, id)
	if err != nil {
		log.Printf("[CONTROLLER] Réservation %s illisible : %v", id, err)
		return "❌ Réservation illisible pour le moment. Réessayez."
	}

	journey := b.Tickets[0]
	var m strings.Builder
	if notice != "" {
		m.WriteString(notice + "\n\n")
	}
	m.WriteString(fmt.Sprintf("🎫 *Réservation %s*\n🧭 %s → %s\n📅 %s\n%s\n\n", b.Reference, journey.Origin, journey.Destination,
		formatDateTime(journey.Date, journey.Time), b.paymentLabel()))
	position := 0
	for _, t := range b.Tickets {
		label := "•"
		if t.Status == "active" {
			position++
			label = fmt.Sprintf("P%d", position)
		}
		m.WriteString(fmt.Sprintf("%s 👤 %s — 💺 %s — %s\n", label, t.PassengerName, seatLabel(t.SeatNumber, t.ClassName), ticketStatusLabel(t.Status)))
	}
	m.WriteString("\n")

	reason := b.closedReason()
	if reason == "" && b.Status != "pending" && len(b.toBoard()) == 0 {
		reason = "⚠️ *Billet déjà utilisé* : il n'y a plus personne à embarquer."
	}
	if reason != "" {
		s.Step = StepControllerSearch
		m.WriteString(reason + "\n\n" + getPromptForStep(s))
		return m.String()
	}

	s.ControllerBookingID = id
	s.Step = StepControllerBooking
	if journey.Date != today() {
		m.WriteString("⚠️ Ce départ n'est pas aujourd'hui.\n\n")
	}
	if b.Status == "pending" {
		m.WriteString(fmt.Sprintf("1️⃣ Encaisser %s et embarquer tout le monde\n2️⃣ Encaisser seulement\n3️⃣ Autre billet", formatPrice(b.amount())))
		return m.String()
	}
	m.WriteString("1️⃣ Embarquer")
	if position > 1 {
		m.WriteString(" tout le monde\n👤 Ou tapez P1, P2… pour un seul passager")
	}
	m.WriteString("\n3️⃣ Autre billet")
	return m.String()
}

func processControllerBooking(s *Session, text string) string {
	if text == "3" {
		s.Step = StepControllerSearch
		return getPromptForStep(s)
	}
	choice := strings.ToUpper(strings.ReplaceAll(text, " ", ""))
	passenger := 0 // the one in "P2", none for "1" and "2"
	if number, found := strings.CutPrefix(choice, "P"); found {
		passenger, _ = strconv.Atoi(number)
	}
	if choice != "1" && choice != "2" && passenger < 1 {
		if len([]rune(text)) >= 6 {
			return searchControllerBookings(s, text) // the next passenger's reference
		}
		return showControllerBooking(s, s.ControllerBookingID, "❌ Choix invalide.")
	}

	id := s.ControllerBookingID
	tx, err := DB.Beginx()
	if err != nil {
		return controllerFailure(err)
	}
	defer tx.Rollback()
	b, err := loadControllerBooking(tx, s.Controller, id)
	if err != nil {
		return controllerFailure(err)
	}
	// The booking may have changed since it was shown, for instance at another counter
	toBoard := b.toBoard()
	pay := b.Status == "pending"
	if b.closedReason() != "" || !pay && (choice == "2" || len(toBoard) == 0) || pay && passenger > 0 || passenger > len(toBoard) {
		tx.Rollback()
		return showControllerBooking(s, id, "❌ Cette action n'est pas possible.")
	}

	if pay {
		if err := takeCash(tx, b); err != nil {
			return controllerFailure(err)
		}
	}
	if choice == "2" {
		toBoard = nil
	} else if passenger > 0 {
		toBoard = toBoard[passenger-1 : passenger]
	}
	for _, t := range toBoard {
		if _, err := tx.Exec(`UPDATE tickets SET status = 'checked_in', checked_in_at = NOW(), updated_at = NOW() WHERE id = $1`, t.ID); err != nil {
			return controllerFailure(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return controllerFailure(err)
	}

	var done []string
	if pay {
		log.Printf("[CONTROLLER] Agent %s : %.2f USD encaissés pour %s", s.Controller.UserID, b.amount(), b.Reference)
		done = append(done, "✅ Encaissé : "+formatPrice(b.amount()))
		go notifyCashReceived(b)
	}
	if len(toBoard) > 0 {
		log.Printf("[CONTROLLER] Agent %s : %d passager(s) embarqué(s) pour %s", s.Controller.UserID, len(toBoard), b.Reference)
		done = append(done, fmt.Sprintf("✅ Embarqué(s) : %d", len(toBoard)))
	}
	return showControllerBooking(s, id, strings.Join(done, "\n"))
}

func controllerFailure(err error) string {
	log.Printf("[CONTROLLER] Opération impossible : %v", err)
	return "❌ L'opération a échoué, rien n'a été enregistré. Réessayez."
}

// takeCash records the payment of the whole booking.
func takeCash(tx *sqlx.Tx, b *controllerBooking) error {
	if _, err := tx.Exec(`UPDATE bookings SET status = 'confirmed', payment_method = 'cash', updated_at = NOW() WHERE id = $1`, b.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO payments (reference, amount, currency, payment_method, status, description, booking_reference)
		VALUES ($1, $2, 'USD', 'CASH', 'SUCCESS', 'Paiement espèces au guichet', $3)
		ON CONFLICT (reference) DO UPDATE SET amount = EXCLUDED.amount, status = 'SUCCESS', updated_at = NOW()`,
		b.Reference+"_cash", b.amount(), b.Reference); err != nil {
		return err
	}
	_, err := tx.Exec(`
		UPDATE tickets SET payment_validated = TRUE, updated_at = NOW()
		WHERE booking_id = $1 AND status NOT IN ('cancelled', 'refunded')`, b.ID)
	return err
}

// notifyCashReceived writes once to each phone number of the booking.
func notifyCashReceived(b *controllerBooking) {
	defer recoverNotification(b.Reference)
	sent := map[string]bool{}
	for _, t := range b.Tickets {
		phone, ok := normalizePhone(t.PassengerPhone)
		if !ok || sent[phone] || t.Status == "cancelled" || t.Status == "refunded" {
			continue
		}
		sent[phone] = true
		SendText(types.NewJID(phone, types.DefaultUserServer), fmt.Sprintf(
			"✅ *Paiement en espèces reçu !*\n\n📌 Réservation : %s\n🧭 %s → %s\n📅 %s\n💰 Montant : %s\n\nVotre billet est validé. Bon voyage !",
			b.Reference, t.Origin, t.Destination, formatDateTime(t.Date, t.Time), formatPrice(b.amount())))
	}
}
