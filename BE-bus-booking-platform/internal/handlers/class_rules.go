package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

var (
	errBusNotFound   = errors.New("bus not found")
	errClassNotFound = errors.New("class not found")
)

// changeClasses runs change on the classes of a boat. With checkLayout, it keeps the
// change only if the classes still fit in the boat and every ticket sold on a coming
// journey keeps its seat. It locks the boat and its journeys, so no seat is sold meanwhile.
func changeClasses(db *sqlx.DB, busID, orgID string, checkLayout bool, change func(tx *sqlx.Tx) error) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var bus models.Bus
	err = tx.Get(&bus, `SELECT * FROM buses WHERE id::text = $1 AND organization_id = $2 FOR UPDATE`, busID, orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return errBusNotFound
	}
	if err != nil {
		return err
	}
	if bus.VehicleType != "bateau" {
		return inputError{"classes can only be created for bateau vehicle type"}
	}
	var journeys []string
	if err := tx.Select(&journeys, `
		SELECT id FROM journeys
		WHERE bus_id = $1 AND status NOT IN ('completed', 'cancelled') ORDER BY id FOR UPDATE`, bus.ID); err != nil {
		return err
	}
	misplacedBefore, err := misplacedTickets(tx, journeys)
	if err != nil {
		return err
	}

	if err := change(tx); err != nil {
		return err
	}
	if !checkLayout {
		return tx.Commit()
	}

	rows := []models.Class{}
	if err := tx.Select(&rows, `SELECT * FROM classes WHERE bus_id = $1 AND is_active`, bus.ID); err != nil {
		return err
	}
	if len(rows) > 0 {
		classes := make([]models.CreateClassRequest, len(rows))
		for i, r := range rows {
			classes[i] = models.CreateClassRequest{Name: r.Name, Price: r.Price, AvailableSeats: r.AvailableSeats}
		}
		if err := validateBoatClasses(classes, bus.Capacity); err != nil {
			return err
		}
	}
	misplaced, err := misplacedTickets(tx, journeys)
	if err != nil {
		return err
	}
	for id, seat := range misplaced {
		if _, already := misplacedBefore[id]; !already { // an old mismatch must not block every change
			return inputError{fmt.Sprintf("seat %s is already sold on a coming journey, and this change would renumber or remove it", seat)}
		}
	}
	return tx.Commit()
}

// misplacedTickets finds the live tickets whose seat is not one of their class: ticket id
// to seat. Seats are numbered after the class name (VIP-1), so renaming a class moves them.
func misplacedTickets(tx *sqlx.Tx, journeys []string) (map[string]string, error) {
	misplaced := map[string]string{}
	for _, journeyID := range journeys {
		classes, err := models.JourneyClasses(tx, journeyID)
		if err != nil {
			return nil, err
		}
		byID := map[string]models.Class{}
		for _, class := range classes {
			byID[class.ID] = class
		}
		var tickets []struct {
			ID      string `db:"id"`
			Seat    string `db:"seat_number"`
			ClassID string `db:"class_id"`
		}
		if err := tx.Select(&tickets, `
			SELECT id, seat_number, class_id FROM tickets
			WHERE journey_id = $1 AND class_id IS NOT NULL AND status IN ('active', 'checked_in')`, journeyID); err != nil {
			return nil, err
		}
		for _, t := range tickets {
			class, onSale := byID[t.ClassID]
			if !onSale {
				continue // class taken off sale: its seats are not sold again
			}
			if seat, ok := class.Seat(t.Seat); !ok || seat != t.Seat {
				misplaced[t.ID] = t.Seat
			}
		}
	}
	return misplaced, nil
}

// respondClassError answers 404 when the boat or the class does not exist.
func respondClassError(c *gin.Context, action string, err error) {
	if errors.Is(err, errBusNotFound) || errors.Is(err, errClassNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	respondError(c, action, err)
}
