package models

import (
	"database/sql"

	"github.com/jmoiron/sqlx"
)

// setClassPrice is the price somebody has set for class c on journey j, or NULL.
// Class names are compared without case or spaces, like the class codes of a route.
const setClassPrice = `COALESCE(
			NULLIF((SELECT price FROM journey_class_prices WHERE journey_id = j.id AND class_id = c.id), 0),
			(SELECT NULLIF(price, 0) FROM route_class_prices
				WHERE route_id = j.route_id
				AND UPPER(REGEXP_REPLACE(class_name, '\s', '', 'g')) = UPPER(REGEXP_REPLACE(c.name, '\s', '', 'g'))
				LIMIT 1),
			NULLIF(c.price, 0))`

// journeyClassQuery reads the boat classes as they apply to one journey:
//   - price: the journey price if set, else the route price for that class, else the
//     class default, else the route base price. A price of 0 means "not set".
//   - available_seats: the seats of the class minus those sold on this journey.
//     Cancelled tickets free their seat. classes.available_seats itself is the total
//     number of seats in the class and is never decremented.
const journeyClassQuery = `
	SELECT c.id, c.bus_id, c.name,
		COALESCE(` + setClassPrice + `, r.base_price) AS price,
		GREATEST(c.available_seats - (
			SELECT COUNT(*) FROM tickets t
			WHERE t.journey_id = j.id AND t.class_id = c.id AND t.status IN ('active', 'checked_in')
		), 0) AS available_seats,
		c.available_seats AS total_seats,
		COALESCE(c.seat_configuration, 'null'::jsonb) AS seat_configuration,
		c.is_active, c.created_at, c.updated_at
	FROM journeys j
	JOIN routes r ON r.id = j.route_id
	JOIN classes c ON c.bus_id = j.bus_id AND c.is_active
	WHERE j.id = $1`

// JourneyClasses returns the active classes of a journey with their price and free
// seats, cheapest first.
func JourneyClasses(q sqlx.Queryer, journeyID string) ([]Class, error) {
	classes := []Class{}
	if err := sqlx.Select(q, &classes, journeyClassQuery+` ORDER BY price, c.name`, journeyID); err != nil {
		return classes, err
	}
	var seats []string
	if err := sqlx.Select(q, &seats, `
		SELECT seat_number FROM tickets
		WHERE journey_id = $1 AND status NOT IN ('cancelled', 'refunded')`, journeyID); err != nil {
		return classes, err
	}
	used := map[string]bool{}
	for _, seat := range seats {
		used[seat] = true
	}
	prefixes := seatPrefixes(classes)
	for i := range classes {
		classes[i].fillSeats(prefixes[classes[i].ID], used)
	}
	return classes, nil
}

// JourneyClass returns one active class of a journey, or sql.ErrNoRows if the class
// does not belong to the journey's boat. Lock the journey first to sell seats safely.
func JourneyClass(q sqlx.Queryer, journeyID, classID string) (Class, error) {
	classes, err := JourneyClasses(q, journeyID)
	if err != nil {
		return Class{}, err
	}
	for _, class := range classes {
		if class.ID == classID {
			return class, nil
		}
	}
	return Class{}, sql.ErrNoRows
}

// UnpricedClasses names the classes of a journey that nobody has priced. They would be
// sold at the route base price, which is the price of the cheapest class.
func UnpricedClasses(q sqlx.Queryer, journeyID string) ([]string, error) {
	names := []string{}
	err := sqlx.Select(q, &names, `
		SELECT c.name FROM journeys j
		JOIN classes c ON c.bus_id = j.bus_id AND c.is_active
		WHERE j.id = $1 AND `+setClassPrice+` IS NULL
		ORDER BY c.name`, journeyID)
	return names, err
}
