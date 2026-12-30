package handlers

import (
	"database/sql"
	"errors"
	"log"
	"net/http"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

// selectBoatClass validates the class chosen for a boat booking and returns it with its
// price and remaining seats on this journey. It also checks the seats, and rewrites them
// with their full number ("3" becomes "VIP-3"). The journey must already be locked by tx.
// On failure it writes the HTTP response and returns false.
func selectBoatClass(c *gin.Context, tx *sqlx.Tx, journeyID string, requested *string, seats []models.BookSeat) (models.Class, bool) {
	classID := ""
	if requested != nil {
		classID = *requested
	}
	for _, seat := range seats {
		if seat.ClassID == nil || *seat.ClassID == "" {
			continue
		}
		if classID == "" {
			classID = *seat.ClassID
		}
		if *seat.ClassID != classID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "all seats of a booking must be in the same class"})
			return models.Class{}, false
		}
	}
	if classID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "class_id is required for bateau journeys"})
		return models.Class{}, false
	}

	class, err := models.JourneyClass(tx, journeyID, classID)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "class not found or inactive"})
		return class, false
	}
	if err != nil {
		log.Printf("selectBoatClass: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to validate class"})
		return class, false
	}
	if class.AvailableSeats < len(seats) {
		c.JSON(http.StatusConflict, gin.H{"error": "not enough seats available in selected class"})
		return class, false
	}

	free := map[string]bool{}
	for _, seat := range class.FreeSeats {
		free[seat] = true
	}
	for i := range seats {
		number, ok := class.Seat(seats[i].SeatNumber)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "seat " + seats[i].SeatNumber + " does not exist in class " + class.Name})
			return class, false
		}
		if !free[number] {
			c.JSON(http.StatusConflict, gin.H{"error": "seat " + number + " is already booked"})
			return class, false
		}
		free[number] = false
		seats[i].SeatNumber = number
	}
	return class, true
}
