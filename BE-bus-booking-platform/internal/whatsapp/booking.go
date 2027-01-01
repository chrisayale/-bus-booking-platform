package whatsapp

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/bus-booking/BE-bus-booking-platform/internal/utils"
	"github.com/jmoiron/sqlx"
)

var DB *sqlx.DB
var QRSecret string
var AppURL string

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func enrichJourneys(journeys []models.Journey) []JourneyResult {
	var results []JourneyResult
	for _, j := range journeys {
		var route models.Route
		if err := DB.Get(&route, `SELECT * FROM routes WHERE id=$1`, j.RouteID); err != nil {
			continue
		}
		var org models.Organization
		DB.Get(&org, `SELECT * FROM organizations WHERE id=$1`, j.OrganizationID)
		var bus models.Bus
		DB.Get(&bus, `SELECT * FROM buses WHERE id=$1`, j.BusID)

		vehicleType := j.VehicleType
		if vehicleType == "" {
			vehicleType = bus.VehicleType
		}

		journeyResult := JourneyResult{
			ID:              j.ID,
			Origin:          route.Origin,
			Destination:     route.Destination,
			Date:            j.DepartureDate,
			Time:            j.DepartureTime,
			ArrivalDate:     j.ArrivalDate,
			ArrivalTime:     j.ArrivalTime,
			Price:           route.BasePrice,
			AgencyName:      org.Name,
			AgencyPhone:     derefStr(org.Phone),
			BusRegistration: bus.RegistrationNumber,
			VehicleType:     vehicleType,
			Classes:         nil,
		}

		// For bateau, fetch available classes
		if vehicleType == "bateau" {
			classes, err := models.JourneyClasses(DB, j.ID)
			if err != nil {
				log.Printf("[ERROR] Classes du voyage %s illisibles : %v", j.ID, err)
			}
			for _, c := range classes {
				journeyResult.Classes = append(journeyResult.Classes, ClassInfo{
					ID:             c.ID,
					Name:           c.Name,
					Price:          c.Price,
					AvailableSeats: c.AvailableSeats,
				})
			}
			if len(classes) > 0 {
				journeyResult.Price = classes[0].Price // cheapest first
			}
		}

		results = append(results, journeyResult)
	}
	return results
}

// containing returns the ILIKE pattern of the texts that contain this one.
func containing(text string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text) + "%"
}

// SearchJourneys returns the journeys that can still be booked, soonest first. An empty
// place, date or agency matches all of them.
func SearchJourneys(origin, destination, date, agencyID string, limit int) ([]JourneyResult, error) {
	var journeys []models.Journey
	err := DB.Select(&journeys, `
		SELECT j.id, j.organization_id, j.route_id, j.bus_id,
			j.departure_date::text, j.departure_time::text,
			j.arrival_date::text, j.arrival_time::text,
			j.status, j.vehicle_type, j.created_at, j.updated_at
		FROM journeys j
		JOIN routes r ON j.route_id = r.id
		JOIN organizations o ON j.organization_id = o.id
		WHERE o.is_active AND j.status IN ('scheduled', 'boarding')
		  AND j.departure_date + j.departure_time > $1::timestamp
		  AND r.origin ILIKE $2 AND r.destination ILIKE $3
		  AND ($4 = '' OR j.departure_date::text = $4)
		  AND ($5 = '' OR o.id::text = $5)
		ORDER BY j.departure_date, j.departure_time
		LIMIT $6`,
		localNow(), containing(origin), containing(destination), date, agencyID, limit)
	if err != nil {
		return nil, err
	}
	return enrichJourneys(journeys), nil
}

type CreatedTicket struct {
	ID               string  `db:"id"`
	SeatNumber       string  `db:"seat_number"`
	ClassName        string  `db:"class_name"`
	PassengerName    string  `db:"passenger_name"`
	PassengerPhone   string  `db:"passenger_phone"`
	Price            float64 `db:"price"`
	Status           string  `db:"status"`
	QRToken          string  `db:"qr_token"`
	Origin           string  `db:"origin"`
	Destination      string  `db:"destination"`
	Date             string  `db:"date"`
	DepartureTime    string  `db:"departure_time"`
	ArrivalDate      string  `db:"arrival_date"`
	ArrivalTime      string  `db:"arrival_time"`
	AgencyName       string  `db:"agency_name"`
	AgencyPhone      string  `db:"agency_phone"`
	BusRegistration  string  `db:"bus_registration"`
	BookingReference string  `db:"booking_reference"`
	BookingStatus    string  `db:"booking_status"`
	PaymentMethod    string  `db:"payment_method"`
}

// CreateGuestBookingWithClass creates a guest booking with optional class selection for bateau
func CreateGuestBookingWithClass(journeyID, guestName, guestEmail string, passengers []PassengerDraft, paymentMethod, classID string) ([]CreatedTicket, string, error) {
	tx, err := DB.Beginx()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()

	// Seats are given by the bot, not chosen: replace those sold since they were given
	if err := ensureFreeSeats(tx, journeyID, classID, passengers); err != nil {
		return nil, "", err
	}
	tickets, ref, err := createGuestBookingTx(tx, journeyID, guestName, guestEmail, passengers, paymentMethod, classID)
	if err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return tickets, ref, nil
}

// createGuestBookingTx creates the booking and its tickets in the caller's transaction.
func createGuestBookingTx(tx *sqlx.Tx, journeyID, guestName, guestEmail string, passengers []PassengerDraft, paymentMethod, classID string) ([]CreatedTicket, string, error) {
	var journey models.Journey
	if err := tx.Get(&journey, `SELECT * FROM journeys WHERE id=$1 FOR UPDATE`, journeyID); err != nil {
		return nil, "", err
	}

	// Get vehicle type
	vehicleType := journey.VehicleType
	if vehicleType == "" {
		var bus models.Bus
		tx.Get(&bus, `SELECT vehicle_type FROM buses WHERE id=$1`, journey.BusID)
		vehicleType = bus.VehicleType
	}

	// For bateau, validate class_id and get class price
	var pricePerSeat float64
	var destination string
	if vehicleType == "bateau" {
		if classID == "" {
			return nil, "", fmt.Errorf("class_id is required for bateau journeys")
		}
		class, err := models.JourneyClass(tx, journeyID, classID)
		if err != nil {
			return nil, "", fmt.Errorf("classe invalide ou indisponible")
		}
		if class.AvailableSeats < len(passengers) {
			return nil, "", fmt.Errorf("places insuffisantes dans cette classe (disponible: %d)", class.AvailableSeats)
		}
		pricePerSeat = class.Price
		tx.Get(&destination, `SELECT destination FROM routes WHERE id=$1`, journey.RouteID)
	} else {
		// Bus/moto: use route base price
		tx.Get(&pricePerSeat, `SELECT base_price FROM routes WHERE id=$1`, journey.RouteID)
		tx.Get(&destination, `SELECT destination FROM routes WHERE id=$1`, journey.RouteID)
	}

	// Check seat availability
	for _, p := range passengers {
		var count int
		tx.Get(&count, `SELECT COUNT(*) FROM tickets WHERE journey_id=$1 AND seat_number=$2 AND status IN ('active', 'checked_in')`, journeyID, p.SeatNumber)
		if count > 0 {
			return nil, "", fmt.Errorf("le siège %s est déjà pris", p.SeatNumber)
		}
	}

	totalAmount := pricePerSeat * float64(len(passengers))

	bookingRef, err := utils.GenerateReference()
	if err != nil {
		return nil, "", err
	}

	// Determine booking status based on payment method
	bookingStatus := "confirmed"
	if paymentMethod == "cash" {
		bookingStatus = "pending"
	}

	var bookingID string
	err = tx.QueryRowx(`
		INSERT INTO bookings (booking_reference, guest_email, guest_name, total_amount, status, payment_method)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`,
		bookingRef, guestEmail, guestName, totalAmount, bookingStatus, paymentMethod,
	).Scan(&bookingID)
	if err != nil {
		return nil, "", err
	}

	var tickets []CreatedTicket
	for _, p := range passengers {
		qrToken, err := utils.GenerateQRToken(bookingID+"-"+p.SeatNumber, journeyID, p.SeatNumber, QRSecret)
		if err != nil {
			return nil, "", err
		}
		tok, err := utils.GenerateDownloadToken()
		if err != nil {
			return nil, "", err
		}
		expiry := time.Now().Add(7 * 24 * time.Hour)

		_, err = tx.Exec(`
			INSERT INTO tickets (booking_id, journey_id, seat_number, passenger_name, passenger_phone, price, qr_token, download_token, download_token_expires_at, payment_validated, class_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			bookingID, journeyID, p.SeatNumber, p.Name, models.NullString(p.Phone), pricePerSeat, qrToken, tok, expiry, paymentMethod != "cash", models.NullString(classID),
		)
		if err != nil {
			return nil, "", err
		}

		tickets = append(tickets, CreatedTicket{
			Destination:    destination,
			SeatNumber:     p.SeatNumber,
			PassengerName:  p.Name,
			PassengerPhone: p.Phone,
			Price:          pricePerSeat,
			QRToken:        qrToken,
			BookingStatus:  bookingStatus,
			PaymentMethod:  paymentMethod,
		})
	}

	return tickets, bookingRef, nil
}

func GetBookedSeats(journeyID string) ([]string, error) {
	var seats []string
	err := DB.Select(&seats, `SELECT seat_number FROM tickets WHERE journey_id=$1 AND status IN ('active', 'checked_in')`, journeyID)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return seats, nil
}
