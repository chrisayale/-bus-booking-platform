package whatsapp

import (
	"fmt"
	"strings"

	"github.com/lib/pq"
	"go.mau.fi/whatsmeow/types"
)

const ticketQuery = `
	SELECT t.id, t.seat_number, t.passenger_name, COALESCE(t.passenger_phone, '') AS passenger_phone,
		t.price, t.status, t.qr_token, COALESCE(c.name, '') AS class_name,
		r.origin, r.destination,
		j.departure_date::text AS date, j.departure_time::text AS departure_time,
		j.arrival_date::text AS arrival_date, j.arrival_time::text AS arrival_time,
		o.name AS agency_name, COALESCE(o.phone, '') AS agency_phone, bus.registration_number AS bus_registration,
		b.booking_reference, b.status AS booking_status, COALESCE(b.payment_method, '') AS payment_method
	FROM tickets t
	JOIN bookings b ON b.id = t.booking_id
	JOIN journeys j ON j.id = t.journey_id
	JOIN routes r ON r.id = j.route_id
	JOIN organizations o ON o.id = j.organization_id
	JOIN buses bus ON bus.id = j.bus_id
	LEFT JOIN classes c ON c.id = t.class_id `

// GetMyTickets returns the coming tickets of a WhatsApp user: those in their name or
// phone number, and those they booked here for others.
func GetMyTickets(sender types.JID, phone string) ([]CreatedTicket, error) {
	numbers := pq.StringArray{}
	if sender.Server == types.DefaultUserServer || phone != sender.User { // the real number is known
		numbers = append(numbers, phone)
		if congolesePhone(phone) {
			numbers = append(numbers, phone[3:], "0"+phone[3:])
		}
	}
	var tickets []CreatedTicket
	err := DB.Select(&tickets, ticketQuery+`
		WHERE (REGEXP_REPLACE(t.passenger_phone, '\D', '', 'g') = ANY($1) OR b.guest_email = ANY($2))
		  AND t.status NOT IN ('cancelled', 'refunded') AND b.status NOT IN ('cancelled', 'refunded')
		  AND j.departure_date >= $3::date - 1
		ORDER BY j.departure_date, j.departure_time, t.seat_number LIMIT 20`,
		numbers, pq.StringArray{guestEmail(phone), guestEmail(sender.User)}, today())
	return tickets, err
}

func GetTicketDetailsByID(ticketID string) (*CreatedTicket, error) {
	var ticket CreatedTicket
	if err := DB.Get(&ticket, ticketQuery+`WHERE t.id = $1`, ticketID); err != nil {
		return nil, err
	}
	return &ticket, nil
}

func ticketJourney(t *CreatedTicket) JourneyResult {
	return JourneyResult{
		Origin: t.Origin, Destination: t.Destination,
		Date: t.Date, Time: t.DepartureTime, ArrivalDate: t.ArrivalDate, ArrivalTime: t.ArrivalTime,
		AgencyName: t.AgencyName, AgencyPhone: t.AgencyPhone, BusRegistration: t.BusRegistration,
	}
}

func paymentLabel(bookingStatus, method string, amount float64) string {
	switch {
	case bookingStatus == "cancelled" || bookingStatus == "refunded":
		return "⛔ Annulée"
	case bookingStatus == "pending":
		return "🔴 À payer : " + formatPrice(amount)
	case method == "cash":
		return "🟢 Payée en espèces"
	case method == "mobile_money":
		return "🟢 Payée par Mobile Money"
	case method == "card":
		return "🟢 Payée par carte"
	}
	return "🟠 Réservée sur le site"
}

func ticketStatusLabel(status string) string {
	return valueOr(map[string]string{
		"active": "à embarquer", "checked_in": "✅ embarqué", "missed": "absent",
		"cancelled": "⛔ annulé", "refunded": "⛔ remboursé",
	}[status], status)
}

func seatLabel(seat, class string) string {
	if class == "" {
		return seat
	}
	return seat + " (" + class + ")"
}

func formatMyTickets(tickets []CreatedTicket) string {
	var b strings.Builder
	b.WriteString("🎫 *Vos billets à venir* :\n\n")
	for i, t := range tickets {
		b.WriteString(fmt.Sprintf("%s %s → %s, %s\n   👤 %s — 💺 %s\n   %s\n\n", numberEmoji(i+1), t.Origin, t.Destination,
			formatDateTime(t.Date, t.DepartureTime), t.PassengerName, seatLabel(t.SeatNumber, t.ClassName), paymentLabel(t.BookingStatus, t.PaymentMethod, t.Price)))
	}
	b.WriteString("Tapez le numéro d'un billet pour le recevoir.")
	return b.String()
}

func formatTicketDetail(t *CreatedTicket) string {
	return fmt.Sprintf("🎫 *Billet %s*\n\n👤 Passager : %s\n📱 Téléphone : %s\n🏢 Agence : %s\n🧭 Trajet : %s → %s\n📅 Départ : %s\n🏁 Arrivée : %s\n💺 Siège : %s\n💰 Prix : %s\n💳 Réservation : %s\n📊 Billet : %s",
		t.BookingReference, t.PassengerName, valueOr(t.PassengerPhone, "non indiqué"), t.AgencyName, t.Origin, t.Destination,
		formatDateTime(t.Date, t.DepartureTime), formatDateTime(t.ArrivalDate, t.ArrivalTime), seatLabel(t.SeatNumber, t.ClassName),
		formatPrice(t.Price), paymentLabel(t.BookingStatus, t.PaymentMethod, t.Price), ticketStatusLabel(t.Status))
}
