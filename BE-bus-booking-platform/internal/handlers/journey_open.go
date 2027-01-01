package handlers

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

// journeyOpenSQL is true while journey j can still be booked: it is scheduled or
// boarding and has not left yet. Departure times are local, and the WhatsApp bot
// applies the same rule.
const journeyOpenSQL = `(j.status IN ('scheduled', 'boarding')
	AND j.departure_date + j.departure_time > NOW() AT TIME ZONE 'Africa/Lubumbashi')`

// requireOpenJourney refuses the booking of a journey that is cancelled, finished or
// gone. The journey must already be locked by tx. On failure it writes the HTTP
// response and returns false.
func requireOpenJourney(c *gin.Context, tx *sqlx.Tx, journeyID string) bool {
	var open bool
	if err := tx.Get(&open, `SELECT `+journeyOpenSQL+` FROM journeys j WHERE j.id = $1`, journeyID); err != nil {
		log.Printf("requireOpenJourney: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to check journey"})
		return false
	}
	if !open {
		c.JSON(http.StatusConflict, gin.H{"error": "this journey is no longer open for booking"})
		return false
	}
	return true
}
