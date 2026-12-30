package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

// inputError is a mistake in the request, safe to show to the user.
type inputError struct{ msg string }

func (e inputError) Error() string { return e.msg }

// respondError answers 400 for an inputError and a generic 500 for anything else.
func respondError(c *gin.Context, action string, err error) {
	var input inputError
	if errors.As(err, &input) {
		c.JSON(http.StatusBadRequest, gin.H{"error": input.msg})
		return
	}
	log.Printf("%s: %v", action, err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to " + action})
}

// classCode identifies a class by name whatever its case and spaces: "Vip " and "VIP"
// are the same class. The SQL of models.JourneyClasses compares names the same way.
func classCode(name string) string {
	code := []rune(strings.ToUpper(strings.Join(strings.Fields(name), "")))
	return string(code[:min(len(code), 20)])
}

// saveRouteClassPrices replaces the price list of a boat route. The base price of the
// route follows its cheapest class.
func saveRouteClassPrices(tx *sqlx.Tx, route *models.Route, prices []models.CreateRouteClassPrice) error {
	if len(prices) == 0 {
		return inputError{"class_prices are required for bateau routes"}
	}
	if _, err := tx.Exec(`DELETE FROM route_class_prices WHERE route_id = $1`, route.ID); err != nil {
		return err
	}

	seen := map[string]bool{}
	cheapest := math.Inf(1)
	route.ClassPrices = nil
	for _, p := range prices {
		name := strings.Join(strings.Fields(p.ClassName), " ")
		if name == "" && p.ClassID != "" {
			err := tx.Get(&name, `
				SELECT c.name FROM classes c JOIN buses b ON b.id = c.bus_id
				WHERE c.id::text = $1 AND b.organization_id = $2 AND c.is_active`, p.ClassID, route.OrganizationID)
			if errors.Is(err, sql.ErrNoRows) {
				return inputError{"class not found: " + p.ClassID}
			}
			if err != nil {
				return err
			}
		}
		code := classCode(name)
		switch {
		case code == "":
			return inputError{"class name is required"}
		case p.Price < 0.01:
			return inputError{fmt.Sprintf("price of class %s must be greater than 0", name)}
		case seen[code]:
			return inputError{fmt.Sprintf("class %s has more than one price", name)}
		}
		seen[code] = true
		cheapest = math.Min(cheapest, p.Price)

		var saved models.RouteClassPrice
		if err := tx.Get(&saved, `
			INSERT INTO route_class_prices (route_id, class_name, class_code, price)
			VALUES ($1, $2, $3, $4)
			RETURNING id, route_id, class_name, class_code, price, created_at, updated_at`,
			route.ID, name, code, p.Price); err != nil {
			return err
		}
		route.ClassPrices = append(route.ClassPrices, saved)
	}
	sort.SliceStable(route.ClassPrices, func(a, b int) bool {
		return route.ClassPrices[a].Price < route.ClassPrices[b].Price
	})

	route.BasePrice = cheapest
	_, err := tx.Exec(`UPDATE routes SET base_price = $1, updated_at = NOW() WHERE id = $2`, cheapest, route.ID)
	return err
}

// UpdateRouteClassPrices changes the price list of a boat route. It applies to every
// journey that has no price of its own; tickets already sold keep their price.
func (h *B2BHandler) UpdateRouteClassPrices(c *gin.Context) {
	var req struct {
		ClassPrices []models.CreateRouteClassPrice `json:"class_prices"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tx, err := h.DB.Beginx()
	if err != nil {
		respondError(c, "update class prices", err)
		return
	}
	defer tx.Rollback()

	var route models.Route
	err = tx.Get(&route, `SELECT * FROM routes WHERE id::text = $1 AND organization_id::text = $2 FOR UPDATE`,
		c.Param("id"), c.GetString("org_id"))
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "route not found"})
		return
	}
	if err == nil && route.VehicleType != "bateau" {
		err = inputError{"class prices only apply to bateau routes"}
	}
	if err == nil {
		err = saveRouteClassPrices(tx, &route, req.ClassPrices)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		respondError(c, "update class prices", err)
		return
	}
	c.JSON(http.StatusOK, route)
}

// saveJourneyClassPrices stores the prices that differ from the route's for one journey,
// then checks that every class of the boat can be sold at a price somebody has set.
func saveJourneyClassPrices(tx *sqlx.Tx, journeyID, busID string, prices map[string]float64) error {
	for classID, price := range prices {
		if price < 0 {
			return inputError{"class price cannot be negative"}
		}
		if price == 0 {
			continue // not set: the route price applies
		}
		if _, err := tx.Exec(`
			INSERT INTO journey_class_prices (journey_id, class_id, price)
			SELECT $1, id, $3 FROM classes WHERE id::text = $2 AND bus_id = $4
			ON CONFLICT (journey_id, class_id) DO UPDATE SET price = EXCLUDED.price, updated_at = NOW()`,
			journeyID, classID, price, busID); err != nil {
			return err
		}
	}

	classes, err := models.JourneyClasses(tx, journeyID)
	if err != nil {
		return err
	}
	if len(classes) == 0 {
		return inputError{"this boat has no class: add its classes before scheduling a journey"}
	}
	unpriced, err := models.UnpricedClasses(tx, journeyID)
	if err != nil {
		return err
	}
	if len(unpriced) > 0 {
		return inputError{"no price set for: " + strings.Join(unpriced, ", ")}
	}
	return nil
}

// validateBoatClasses cleans the class names of a new boat and checks its seats.
func validateBoatClasses(classes []models.CreateClassRequest, capacity int) error {
	if len(classes) == 0 {
		return inputError{"a boat needs at least one class"}
	}
	seen := map[string]bool{}
	total := 0
	for i := range classes {
		classes[i].Name = strings.Join(strings.Fields(classes[i].Name), " ")
		code := classCode(classes[i].Name)
		if code == "" || classes[i].AvailableSeats < 1 || classes[i].Price < 0 {
			return inputError{"every class needs a name and at least one seat"}
		}
		if seen[code] {
			return inputError{fmt.Sprintf("class %s is listed twice", classes[i].Name)}
		}
		seen[code] = true
		total += classes[i].AvailableSeats
	}
	if total > capacity {
		return inputError{fmt.Sprintf("total classes seats (%d) cannot exceed capacity (%d)", total, capacity)}
	}
	return nil
}
