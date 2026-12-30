package whatsapp

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/bus-booking/BE-bus-booking-platform/internal/payments"
	"github.com/jmoiron/sqlx"
	"go.mau.fi/whatsmeow/types"
)

// ErrPaymentNotFound is returned when no payment matches the FlexPay order number.
var ErrPaymentNotFound = errors.New("payment not found")

// SettlementHint carries what a FlexPay callback claims. It is never trusted to
// decide the outcome: it is only stored, or used to word the failure message.
type SettlementHint struct {
	ProviderReference string
	RawCallback       string
	Message           string
}

// SettlePayment is the only path that turns a payment into tickets. It asks FlexPay
// for the real status, then issues the tickets at most once, whether it is called by
// the callback, the poller or the background worker. It returns the payment status.
func SettlePayment(orderNumber string, hint SettlementHint) (string, error) {
	p, err := payments.GetByOrderNumber(DB, orderNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrPaymentNotFound
	}
	if err != nil {
		return "", err
	}
	if p.BookingReference.Valid {
		return payments.StatusSuccess, nil
	}
	if FlexPay == nil {
		return "", fmt.Errorf("FlexPay non configuré")
	}

	check, err := FlexPay.CheckOrderStatus(orderNumber)
	if err != nil {
		return "", fmt.Errorf("vérification FlexPay impossible: %w", err)
	}

	switch check.Transaction.Status {
	case "0": // Succès
		if err := fulfillPayment(p.ID, hint); err != nil {
			return "", err
		}
		return payments.StatusSuccess, nil
	case "1": // Échec
		changed, err := payments.MarkFailed(DB, orderNumber, hint.RawCallback)
		if err != nil {
			return "", err
		}
		if changed {
			go notifyPaymentFailure(p, hint.Message)
			return payments.StatusFailed, nil
		}
	}
	// En attente ou non trouvé : le statut enregistré reste valable
	return p.Status, nil
}

// fulfillPayment issues the tickets of a payment confirmed by FlexPay. The booking and
// its link to the payment are committed together. If the tickets cannot be issued, the
// money is still recorded as received and the worker retries.
func fulfillPayment(paymentID string, hint SettlementHint) error {
	tx, err := DB.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Concurrent callers wait here, then see the booking reference already set
	var p payments.Payment
	if err := tx.Get(&p, `SELECT * FROM payments WHERE id = $1 FOR UPDATE`, paymentID); err != nil {
		return err
	}
	if p.BookingReference.Valid {
		return nil
	}

	meta, tickets, ref, bookErr := bookPaidSeats(tx, &p)
	if bookErr == nil {
		if bookErr = payments.MarkFulfilled(tx, p.ID, ref, hint.ProviderReference, hint.RawCallback); bookErr == nil {
			bookErr = tx.Commit()
		}
	}
	if bookErr == nil {
		go notifyPaymentSuccess(&p, meta, tickets, ref)
		return nil
	}

	tx.Rollback()
	log.Printf("[PAYMENT] ⚠️ Paiement %s reçu mais billet non créé : %v", p.Reference, bookErr)
	first, err := payments.MarkPaidWithoutBooking(DB, p.ID, hint.ProviderReference, hint.RawCallback)
	if err != nil {
		return err
	}
	if first {
		go notifyTicketDelayed(&p)
	}
	return nil
}

func bookPaidSeats(tx *sqlx.Tx, p *payments.Payment) (PendingBookingMetadata, []CreatedTicket, string, error) {
	meta, err := paymentMetadata(p)
	if err != nil {
		return meta, nil, "", err
	}
	if len(meta.Passengers) == 0 {
		return meta, nil, "", fmt.Errorf("aucun passager dans le paiement")
	}
	if err := ensureFreeSeats(tx, meta.JourneyID, meta.ClassID, meta.Passengers); err != nil {
		return meta, nil, "", err
	}
	tickets, ref, err := createGuestBookingTx(tx, meta.JourneyID, meta.GuestName, meta.GuestEmail, meta.Passengers, mapPaymentType(meta.PaymentType), meta.ClassID)
	return meta, tickets, ref, err
}

// ensureFreeSeats locks the journey and replaces seats taken while the customer was
// paying. The bot assigns seats itself, so the customer never chose a specific one.
func ensureFreeSeats(tx *sqlx.Tx, journeyID, classID string, passengers []PassengerDraft) error {
	var journey struct {
		Open        bool   `db:"open"`
		Capacity    int    `db:"capacity"`
		VehicleType string `db:"vehicle_type"`
	}
	if err := tx.Get(&journey, `
		SELECT j.status IN ('scheduled', 'boarding') AND j.departure_date >= CURRENT_DATE AS open, b.capacity, j.vehicle_type
		FROM journeys j JOIN buses b ON b.id = j.bus_id
		WHERE j.id = $1 FOR UPDATE OF j`, journeyID); err != nil {
		return fmt.Errorf("voyage introuvable: %w", err)
	}
	if !journey.Open {
		return fmt.Errorf("ce voyage n'est plus ouvert à la réservation")
	}

	var rows []struct {
		Seat   string `db:"seat_number"`
		Active bool   `db:"active"`
	}
	if err := tx.Select(&rows, `
		SELECT seat_number, status IN ('active', 'checked_in') AS active
		FROM tickets WHERE journey_id = $1 AND status NOT IN ('cancelled', 'refunded')`, journeyID); err != nil {
		return err
	}
	used := map[string]bool{}
	occupied := 0
	for _, r := range rows {
		used[r.Seat] = true
		if r.Active {
			occupied++
		}
	}
	if occupied+len(passengers) > journey.Capacity {
		return fmt.Errorf("places insuffisantes (%d occupées sur %d)", occupied, journey.Capacity)
	}

	var seats []string // seats that can be given, in order
	if journey.VehicleType == "bateau" {
		class, err := models.JourneyClass(tx, journeyID, classID)
		if err != nil {
			return fmt.Errorf("classe invalide ou indisponible: %w", err)
		}
		seats = class.FreeSeats
	} else {
		for n := 1; n <= journey.Capacity; n++ {
			if seat := strconv.Itoa(n); !used[seat] {
				seats = append(seats, seat)
			}
		}
	}
	free := map[string]bool{}
	for _, seat := range seats {
		free[seat] = true
	}

	var toReassign []int
	for i, p := range passengers {
		if !free[p.SeatNumber] {
			toReassign = append(toReassign, i)
			continue
		}
		free[p.SeatNumber] = false
	}
	for _, i := range toReassign {
		for len(seats) > 0 && !free[seats[0]] {
			seats = seats[1:]
		}
		if len(seats) == 0 {
			return fmt.Errorf("aucun numéro de siège libre")
		}
		passengers[i].SeatNumber = seats[0]
		free[seats[0]] = false
	}
	return nil
}

func paymentMetadata(p *payments.Payment) (PendingBookingMetadata, error) {
	var meta PendingBookingMetadata
	if !p.Metadata.Valid || p.Metadata.String == "" {
		return meta, fmt.Errorf("paiement %s sans metadata", p.Reference)
	}
	if err := json.Unmarshal([]byte(p.Metadata.String), &meta); err != nil {
		return meta, fmt.Errorf("metadata invalide: %w", err)
	}
	return meta, nil
}

// paymentRecipient returns the WhatsApp address the payment was started from, or the
// customer's phone number for older payments.
func paymentRecipient(meta PendingBookingMetadata) types.JID {
	if meta.RecipientJID != "" {
		if jid, err := types.ParseJID(meta.RecipientJID); err == nil && jid.User != "" {
			return jid.ToNonAD()
		}
	}
	return types.NewJID(CleanPhoneNumber(meta.GuestPhone), types.DefaultUserServer)
}

// waitingFor tells whether the customer is still waiting on this payment, so that one
// who has moved on is not interrupted.
func (s *Session) waitingFor(p *payments.Payment) bool {
	return s.Step == StepPaymentCompleted && s.OrderNumber == p.Reference
}

func recoverNotification(reference string) {
	if r := recover(); r != nil {
		log.Printf("[PAYMENT] Notification impossible pour %s : %v", reference, r)
	}
}

func notifyPaymentSuccess(p *payments.Payment, meta PendingBookingMetadata, tickets []CreatedTicket, ref string) {
	defer recoverNotification(p.Reference)
	jid := paymentRecipient(meta)
	inConversation(jid, func(s *Session) {
		if s.waitingFor(p) {
			s.reset()
		}
	})
	if Client == nil {
		log.Printf("[PAYMENT] WhatsApp non connecté, billets %s non envoyés", ref)
		return
	}

	var journeys []models.Journey
	err := DB.Select(&journeys, `
		SELECT id, organization_id, route_id, bus_id,
			departure_date::text, departure_time::text,
			arrival_date::text, arrival_time::text,
			status, vehicle_type, created_at, updated_at
		FROM journeys WHERE id = $1`, meta.JourneyID)
	if err != nil {
		log.Printf("[PAYMENT] Voyage illisible pour les billets %s : %v", ref, err)
	}

	SendText(jid, fmt.Sprintf("✅ PAIEMENT CONFIRMÉ !\n\n🧾 REÇU DE FACTURATION :\n- Réservation : %s\n- ID Transaction : %s\n- Mode de paiement : %s\n- Montant : %.2f %s\n- Date & Heure : %s\n- Statut : Confirmé & Validé\n\n🎟️ Vos billet(s) sont désormais OFFICIELLEMENT CONFIRMÉ(S).\n⚠️ Veuillez présenter ce(s) billet(s) ou votre code de réservation lors de l'embarquement pour vérification.\n\n🚌 Toute l'équipe d'AyaleTrans vous souhaite un très bon voyage !\n\n📞 Assistance Client :\n- Tél & WhatsApp : +243974645174",
		ref, p.Reference, meta.PaymentType, p.Amount, p.Currency, p.CreatedAt.In(zone).Format("02/01/2006 15:04:05")))

	if results := enrichJourneys(journeys); len(results) > 0 {
		for _, t := range tickets {
			sendTicketCard(jid, ref, results[0], t)
		}
	}
}

func notifyTicketDelayed(p *payments.Payment) {
	defer recoverNotification(p.Reference)
	meta, err := paymentMetadata(p)
	if err != nil {
		return
	}
	jid := paymentRecipient(meta)
	inConversation(jid, func(s *Session) {
		if s.waitingFor(p) {
			s.reset()
		}
	})
	SendText(jid, fmt.Sprintf("⚠️ Votre paiement a bien été reçu, mais votre billet n'a pas encore pu être créé.\n\nNe payez pas une seconde fois. Si vous ne recevez pas votre billet rapidement, contactez le support : +243974645174\n🧾 Référence paiement : %s", p.Reference))
}

func notifyPaymentFailure(p *payments.Payment, providerMessage string) {
	reason := "😔 Votre paiement a échoué."
	msg := strings.ToLower(providerMessage)
	containsAny := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	if containsAny("pin", "incorrect", "invalid", "authentication") {
		reason = "🔒 Votre code PIN est incorrect."
	} else if containsAny("refused", "declined", "not authorized", "transaction failed") {
		reason = "💳 Votre transaction a été refusée par la banque ou l'opérateur."
	}

	notifyPaymentEnded(p, StepPaymentFailed, reason)
}

// notifyPaymentEnded tells the customer that a payment did not succeed, and offers to
// start it again once if they are still waiting on it.
func notifyPaymentEnded(p *payments.Payment, step Step, reason string) {
	meta, err := paymentMetadata(p)
	if err != nil {
		return
	}
	jid := paymentRecipient(meta)
	inConversation(jid, func(s *Session) {
		switch {
		case !s.waitingFor(p):
			reason += "\n\nTapez *menu* pour faire une nouvelle réservation."
		case s.HasRetried:
			s.reset()
			reason += "\n\nLa réservation est annulée. Tapez *menu* pour recommencer."
		default:
			s.Step, s.PaymentError = step, reason
			reason = getPromptForStep(s)
		}
		SendText(jid, reason)
	})
}

// StartOrderStatusPoller checks a new payment every 5 seconds for 5 minutes, in case
// the FlexPay callback is late or never arrives. StartPaymentTimeoutWorker takes over
// after that, or if the server restarts.
func StartOrderStatusPoller(reference, orderNumber string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for attempt := 0; attempt < 60; attempt++ {
		<-ticker.C
		status, err := SettlePayment(orderNumber, SettlementHint{})
		if errors.Is(err, ErrPaymentNotFound) {
			return
		}
		if err != nil {
			log.Printf("[FLEXPAY] Vérification du paiement %s : %v", reference, err)
			continue
		}
		if status != payments.StatusPending {
			return
		}
	}
}

// StartPaymentTimeoutWorker expires unpaid payments and finishes the ones that were
// paid late or whose tickets could not be issued the first time.
func StartPaymentTimeoutWorker() {
	go func() {
		expire := time.NewTicker(10 * time.Second)
		reconcile := time.NewTicker(time.Minute)
		defer expire.Stop()
		defer reconcile.Stop()
		for {
			select {
			case <-expire.C:
				expireStalePayments()
			case <-reconcile.C:
				reconcilePayments()
			}
		}
	}()
}

func expireStalePayments() {
	var stale []payments.Payment
	if err := DB.Select(&stale, `
		SELECT * FROM payments
		WHERE status = $1 AND created_at < NOW() - INTERVAL '300 seconds'
		ORDER BY created_at LIMIT 50`, payments.StatusPending); err != nil {
		log.Printf("[PAYMENT TIMEOUT WORKER] Recherche des paiements expirés : %v", err)
		return
	}

	for _, p := range stale {
		age := time.Since(p.CreatedAt)

		// Last check before expiring: the customer may have paid at the last moment
		if p.OrderNumber.Valid && p.OrderNumber.String != "" {
			status, err := SettlePayment(p.OrderNumber.String, SettlementHint{})
			if err != nil {
				log.Printf("[PAYMENT TIMEOUT WORKER] Paiement %s : %v", p.Reference, err)
				if age < 30*time.Minute {
					continue // FlexPay injoignable : on réessaie au prochain passage
				}
			} else if status != payments.StatusPending {
				continue
			}
		}

		changed, err := payments.MarkExpired(DB, p.ID)
		if err != nil {
			log.Printf("[PAYMENT TIMEOUT WORKER] Expiration du paiement %s : %v", p.Reference, err)
			continue
		}
		// After a long outage, do not message customers about old attempts
		if changed && p.OrderNumber.Valid && age < time.Hour {
			notifyPaymentEnded(&p, StepPaymentExpired, "⌛ Le délai de paiement est dépassé.")
		}
	}
}

func reconcilePayments() {
	var orders []string
	if err := DB.Select(&orders, `
		SELECT order_number FROM payments
		WHERE status IN ($1, $2) AND booking_reference IS NULL
		  AND order_number <> '' AND metadata <> ''
		  AND created_at > NOW() - INTERVAL '1 hour'
		ORDER BY created_at LIMIT 50`, payments.StatusSuccess, payments.StatusExpired); err != nil {
		log.Printf("[PAYMENT TIMEOUT WORKER] Recherche des paiements à finaliser : %v", err)
		return
	}
	for _, o := range orders {
		if _, err := SettlePayment(o, SettlementHint{}); err != nil {
			log.Printf("[PAYMENT TIMEOUT WORKER] Commande %s : %v", o, err)
		}
	}
}
