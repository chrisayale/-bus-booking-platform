package handlers

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/bus-booking/BE-bus-booking-platform/internal/payments"
	"github.com/bus-booking/BE-bus-booking-platform/internal/services"
	"github.com/bus-booking/BE-bus-booking-platform/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

type GuestHandler struct {
	DB           *sqlx.DB
	QRSecret     string
	EmailService *services.EmailService
	AppURL       string
}

func NewGuestHandler(db *sqlx.DB, qrSecret string, emailSvc *services.EmailService, appURL string) *GuestHandler {
	return &GuestHandler{DB: db, QRSecret: qrSecret, EmailService: emailSvc, AppURL: appURL}
}

type GuestCheckoutRequest struct {
	JourneyID  string            `json:"journey_id" binding:"required"`
	GuestEmail string            `json:"guest_email" binding:"required"`
	GuestName  string            `json:"guest_name" binding:"required"`
	Seats      []models.BookSeat `json:"seats" binding:"required,min=1"`
	ClassID    *string           `json:"class_id"` // required for bateau
}

// GuestCheckout books from the website without an account. Nothing is paid yet: the
// booking stays pending until an agent takes the money.
func (h *GuestHandler) GuestCheckout(c *gin.Context) {
	h.checkout(c, "")
}

// CounterCheckout is a sale at the counter of the agency, paid in cash on the spot.
func (h *GuestHandler) CounterCheckout(c *gin.Context) {
	orgID := c.GetString("org_id")
	if orgID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "no organization for this account"})
		return
	}
	h.checkout(c, orgID)
}

// checkout creates the booking. counterOrgID is the agency selling at its counter, or
// empty for the website.
func (h *GuestHandler) checkout(c *gin.Context, counterOrgID string) {
	var req GuestCheckoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tx, err := h.DB.Beginx()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "transaction failed"})
		return
	}
	defer tx.Rollback()

	// Lock journey
	var journey models.Journey
	err = tx.Get(&journey, `SELECT * FROM journeys WHERE id=$1 FOR UPDATE`, req.JourneyID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "journey not found"})
		return
	}
	if counterOrgID != "" && journey.OrganizationID != counterOrgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "this journey belongs to another company"})
		return
	}
	if !requireOpenJourney(c, tx, journey.ID) {
		return
	}

	// For bateau, validate class selection and calculate price from class
	var totalAmount float64
	var classPrice float64
	var classID *string

	if journey.VehicleType == "bateau" {
		class, ok := selectBoatClass(c, tx, journey.ID, req.ClassID, req.Seats)
		if !ok {
			return
		}
		classID = &class.ID
		classPrice = class.Price
		totalAmount = classPrice * float64(len(req.Seats))
	} else {
		// For bus/moto, use route base_price
		var basePrice float64
		tx.Get(&basePrice, `SELECT base_price FROM routes WHERE id=$1`, journey.RouteID)
		totalAmount = basePrice * float64(len(req.Seats))
		classPrice = basePrice
	}

	// Check that each seat is still free
	for _, seat := range req.Seats {
		var count int
		tx.Get(&count, `
			SELECT COUNT(*) FROM tickets WHERE journey_id=$1 AND seat_number=$2 AND status IN ('active', 'checked_in')`,
			req.JourneyID, seat.SeatNumber)
		if count > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "seat " + seat.SeatNumber + " is already booked"})
			return
		}
	}

	// Fetch route details for email
	var route models.Route
	tx.Get(&route, `SELECT * FROM routes WHERE id=$1`, journey.RouteID)
	var departure struct {
		Date string `db:"date"`
		Time string `db:"time"`
	}
	tx.Get(&departure, `
		SELECT TO_CHAR(departure_date, 'DD/MM/YYYY') AS date, TO_CHAR(departure_time, 'HH24:MI') AS time
		FROM journeys WHERE id=$1`, journey.ID)

	// Create booking
	bookingRef, err := utils.GenerateReference()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate booking reference"})
		return
	}
	var booking models.Booking
	err = tx.QueryRowx(`
		INSERT INTO bookings (booking_reference, guest_email, guest_name, total_amount, status, payment_method)
		VALUES ($1, $2, $3, $4, 'pending', 'cash')
		RETURNING id, booking_reference, guest_email, guest_name, total_amount, status, payment_method, created_at, updated_at`,
		bookingRef, req.GuestEmail, req.GuestName, totalAmount,
	).StructScan(&booking)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create booking"})
		return
	}

	// Create tickets with download tokens
	var ticketInfos []services.TicketInfo
	for _, seat := range req.Seats {
		qrToken, err := utils.GenerateQRToken(
			booking.ID+"-"+seat.SeatNumber,
			req.JourneyID,
			seat.SeatNumber,
			h.QRSecret,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate QR"})
			return
		}

		tok, tokErr := utils.GenerateDownloadToken()
		if tokErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate download token"})
			return
		}
		expiry := time.Now().Add(7 * 24 * time.Hour)

		var ticket models.Ticket
		err = tx.QueryRowx(`
			INSERT INTO tickets (booking_id, journey_id, seat_number, passenger_name, passenger_phone,
				boarding_stop_id, dropoff_stop_id, price, qr_token, download_token, download_token_expires_at, class_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
			RETURNING id, booking_id, journey_id, seat_number, passenger_name,passenger_phone,
                boarding_stop_id, dropoff_stop_id, price, qr_token, status, created_at, updated_at, class_id`,
			booking.ID, req.JourneyID, seat.SeatNumber, seat.PassengerName,
			models.NullString(seat.PassengerPhone),
			models.NullString(seat.BoardingStopID), models.NullString(seat.DropoffStopID),
			classPrice, qrToken, tok, expiry, classID,
		).StructScan(&ticket)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create ticket"})
			return
		}
		booking.Tickets = append(booking.Tickets, ticket)

		ticketInfos = append(ticketInfos, services.TicketInfo{
			PassengerName: seat.PassengerName,
			SeatNumber:    seat.SeatNumber,
			Date:          departure.Date,
			Time:          departure.Time,
			Origin:        route.Origin,
			Destination:   route.Destination,
			Price:         fmt.Sprintf("%.2f", classPrice),
		})
	}

	amountDue := fmt.Sprintf("%.2f", totalAmount)
	if counterOrgID != "" {
		if err := payments.RecordCash(tx, booking.ID, bookingRef, totalAmount); err != nil {
			respondError(c, "record the payment", err)
			return
		}
		booking.Status = "confirmed"
		for i := range booking.Tickets {
			booking.Tickets[i].PaymentValidated = true
		}
		amountDue = ""
	}

	if err := tx.Commit(); err != nil {
		respondError(c, "create booking", err)
		return
	}

	// The booking stands whatever happens to the email, so a slow mail server must
	// not delay the answer. The counter makes up an address when the customer has none.
	emailStatus := "skipped"
	if h.EmailService != nil && !strings.HasSuffix(strings.ToLower(req.GuestEmail), "@ayaletrans.local") {
		emailStatus = "queued"
		go func() {
			if err := h.EmailService.SendTicketInvoice(req.GuestEmail, req.GuestName, bookingRef, amountDue, ticketInfos); err != nil {
				log.Printf("GuestCheckout: ticket email of booking %s not sent: %v", bookingRef, err)
			}
		}()
	}

	c.JSON(http.StatusCreated, gin.H{
		"booking":      booking,
		"email_status": emailStatus,
	})
}
