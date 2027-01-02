package handlers

import (
	"database/sql"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

// localZone is the time of Goma, Bukavu and Lubumbashi (UTC+2, no daylight saving time).
// Departure dates and times are stored in this time.
var localZone = time.FixedZone("Africa/Lubumbashi", 2*60*60)

// Overview is what the owner dashboard shows. Sales figures cover the chosen period, by
// booking date. ToCollect, Departures and the alerts describe the situation now.
type Overview struct {
	UpdatedAt time.Time `json:"updated_at"`
	Today     string    `json:"today"`
	Start     string    `json:"start"`

	Collected       float64 `json:"collected"`
	CollectedBefore float64 `json:"collected_before"`
	Booked          int     `json:"booked"`
	BookedBefore    int     `json:"booked_before"`
	SeatsOffered    int     `json:"seats_offered"`
	SeatsFilled     int     `json:"seats_filled"`

	ToCollect        float64 `json:"to_collect"`
	ToCollectTickets int     `json:"to_collect_tickets"`
	ToCollectSoon    float64 `json:"to_collect_soon"` // departures of the next 24 hours
	OverdueJourneys  int     `json:"overdue_journeys"`

	Trend      []TrendPoint     `json:"trend"`
	Methods    []MethodTotal    `json:"methods"`
	Tickets    TicketBreakdown  `json:"tickets"`
	Routes     []RouteTotal     `json:"routes"`
	Departures []DepartureEntry `json:"departures"`
	Fleet      FleetSummary     `json:"fleet"`
}

// TrendPoint is one bar of the chart: a day, a week or a month, from Start to End included.
type TrendPoint struct {
	Start   string  `json:"start"`
	End     string  `json:"end"`
	Amount  float64 `json:"amount"`
	Tickets int     `json:"tickets"`
}

type MethodTotal struct {
	Method  string  `db:"method" json:"method"`
	Amount  float64 `db:"amount" json:"amount"`
	Tickets int     `db:"tickets" json:"tickets"`
}

type TicketBreakdown struct {
	Active    int `db:"active" json:"active"`
	CheckedIn int `db:"checked_in" json:"checked_in"`
	Missed    int `db:"missed" json:"missed"`
	Cancelled int `db:"cancelled" json:"cancelled"`
}

type RouteTotal struct {
	ID          string  `db:"id" json:"id"`
	Origin      string  `db:"origin" json:"origin"`
	Destination string  `db:"destination" json:"destination"`
	Amount      float64 `db:"amount" json:"amount"`
	Tickets     int     `db:"tickets" json:"tickets"`
}

type DepartureEntry struct {
	ID          string  `db:"id" json:"id"`
	Origin      string  `db:"origin" json:"origin"`
	Destination string  `db:"destination" json:"destination"`
	Vehicle     string  `db:"vehicle" json:"vehicle"`
	VehicleType string  `db:"vehicle_type" json:"vehicle_type"`
	DepartsAt   string  `db:"departs_at" json:"departs_at"` // local time, without zone
	Status      string  `db:"status" json:"status"`
	Late        bool    `db:"late" json:"late"`
	Booked      int     `db:"booked" json:"booked"`
	Seats       int     `db:"seats" json:"seats"`
	ToCollect   float64 `db:"to_collect" json:"to_collect"`
}

type FleetSummary struct {
	Vehicles       int `db:"vehicles" json:"vehicles"`
	ActiveVehicles int `db:"active_vehicles" json:"active_vehicles"`
	Routes         int `db:"routes" json:"routes"`
	Upcoming       int `db:"upcoming" json:"upcoming"`
}

// overviewPeriod splits a period that ends today into bars. previous is the start of the
// period it is compared with, which stops at the same point (same elapsed time) as now.
func overviewPeriod(name string, now time.Time) (buckets []time.Time, previous, previousEnd time.Time, ok bool) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, localZone)
	days, step := 0, 1
	switch name {
	case "7d":
		days = 7
	case "30d":
		days = 30
	case "12w":
		days, step = 84, 7
	case "12m":
		first := time.Date(now.Year(), now.Month()-11, 1, 0, 0, 0, 0, localZone)
		for i := 0; i < 12; i++ {
			buckets = append(buckets, first.AddDate(0, i, 0))
		}
		return buckets, first.AddDate(-1, 0, 0), now.AddDate(-1, 0, 0), true
	default:
		return nil, time.Time{}, time.Time{}, false
	}
	first := today.AddDate(0, 0, 1-days)
	for d := 0; d < days; d += step {
		buckets = append(buckets, first.AddDate(0, 0, d))
	}
	return buckets, first.AddDate(0, 0, -days), now.AddDate(0, 0, -days), true
}

const (
	dateLayout = "2006-01-02"

	// liveTicketSQL is true for a ticket that takes, or took, a seat.
	liveTicketSQL = `t.status IN ('active', 'checked_in', 'missed')`

	// unpaidSQL is true when an agent still has to take the cash of ticket t, in booking bk.
	unpaidSQL = `(bk.status = 'pending' AND bk.payment_method = 'cash' AND t.status = 'active')`
)

// GetOverview returns the figures of the owner dashboard. ?period= is 7d, 30d, 12w or 12m.
func (h *AnalyticsHandler) GetOverview(c *gin.Context) {
	now := time.Now().In(localZone)
	buckets, previous, previousEnd, ok := overviewPeriod(c.DefaultQuery("period", "30d"), now)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "period must be 7d, 30d, 12w or 12m"})
		return
	}
	orgID := c.GetString("org_id")
	if orgID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "no agency is linked to this account"})
		return
	}

	// One snapshot for all the queries, so that the figures agree with each other.
	tx, err := h.DB.BeginTxx(c.Request.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err == nil {
		defer tx.Rollback()
		var o *Overview
		if o, err = loadOverview(tx, orgID, now, buckets, previous, previousEnd); err == nil {
			c.JSON(http.StatusOK, o)
			return
		}
	}
	log.Printf("GetOverview: %v", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the dashboard"})
}

func loadOverview(tx *sqlx.Tx, orgID string, now time.Time, buckets []time.Time, previous, previousEnd time.Time) (*Overview, error) {
	// These queries add up many rows. When table statistics are out of date, for example after
	// an import, PostgreSQL picks nested loops for them and takes seconds instead of milliseconds.
	if _, err := tx.Exec(`SET LOCAL enable_nestloop = off`); err != nil {
		return nil, err
	}

	start := buckets[0]
	localNow := now.Format("2006-01-02 15:04:05")
	o := &Overview{
		UpdatedAt: now, Today: now.Format(dateLayout), Start: start.Format(dateLayout),
		Trend: []TrendPoint{}, Methods: []MethodTotal{}, Routes: []RouteTotal{}, Departures: []DepartureEntry{},
	}

	// Sales per local day, added up into the bars.
	var days []struct {
		Day     string  `db:"day"`
		Amount  float64 `db:"amount"`
		Tickets int     `db:"tickets"`
		Booked  int     `db:"booked"`
	}
	if err := tx.Select(&days, `
		SELECT TO_CHAR(t.created_at AT TIME ZONE 'Africa/Lubumbashi', 'YYYY-MM-DD') AS day,
			COALESCE(SUM(t.price) FILTER (WHERE `+collectedSQL+`), 0) AS amount,
			COUNT(*) FILTER (WHERE `+collectedSQL+`) AS tickets,
			COUNT(*) FILTER (WHERE `+liveTicketSQL+`) AS booked
		FROM tickets t
		JOIN bookings bk ON bk.id = t.booking_id
		JOIN journeys j ON j.id = t.journey_id
		WHERE j.organization_id = $1 AND t.created_at >= $2 AND t.created_at <= $3
		GROUP BY day ORDER BY day`, orgID, start, now); err != nil {
		return nil, err
	}
	for i, b := range buckets {
		end := now
		if i+1 < len(buckets) {
			end = buckets[i+1].AddDate(0, 0, -1)
		}
		p := TrendPoint{Start: b.Format(dateLayout), End: end.Format(dateLayout)}
		for _, d := range days {
			if d.Day >= p.Start && d.Day <= p.End {
				p.Amount += d.Amount
				p.Tickets += d.Tickets
				o.Collected += d.Amount
				o.Booked += d.Booked
			}
		}
		o.Trend = append(o.Trend, p)
	}

	if err := tx.QueryRowx(`
		SELECT COALESCE(SUM(t.price) FILTER (WHERE `+collectedSQL+`), 0), COUNT(*) FILTER (WHERE `+liveTicketSQL+`)
		FROM tickets t
		JOIN bookings bk ON bk.id = t.booking_id
		JOIN journeys j ON j.id = t.journey_id
		WHERE j.organization_id = $1 AND t.created_at >= $2 AND t.created_at <= $3`,
		orgID, previous, previousEnd).Scan(&o.CollectedBefore, &o.BookedBefore); err != nil {
		return nil, err
	}

	// Seats of the journeys that left during the period.
	if err := tx.QueryRowx(`
		SELECT COALESCE(SUM(b.capacity), 0), COALESCE(SUM(
			(SELECT COUNT(*) FROM tickets t WHERE t.journey_id = j.id AND `+liveTicketSQL+`)), 0)
		FROM journeys j JOIN buses b ON b.id = j.bus_id
		WHERE j.organization_id = $1 AND j.status <> 'cancelled'
			AND j.departure_date >= $2::date AND j.departure_date + j.departure_time <= $3::timestamp`,
		orgID, o.Start, localNow).Scan(&o.SeatsOffered, &o.SeatsFilled); err != nil {
		return nil, err
	}

	// Cash still to take, for journeys that leave today or later.
	if err := tx.QueryRowx(`
		SELECT COALESCE(SUM(t.price), 0), COUNT(*), COALESCE(SUM(t.price) FILTER (
			WHERE j.departure_date + j.departure_time <= $3::timestamp + INTERVAL '24 hours'), 0)
		FROM tickets t
		JOIN bookings bk ON bk.id = t.booking_id
		JOIN journeys j ON j.id = t.journey_id
		WHERE j.organization_id = $1 AND j.status IN ('scheduled', 'boarding')
			AND j.departure_date >= $2::date AND `+unpaidSQL,
		orgID, o.Today, localNow).Scan(&o.ToCollect, &o.ToCollectTickets, &o.ToCollectSoon); err != nil {
		return nil, err
	}

	if err := tx.Get(&o.OverdueJourneys, `
		SELECT COUNT(*) FROM journeys j
		WHERE j.organization_id = $1 AND j.status IN ('scheduled', 'boarding')
			AND j.departure_date + j.departure_time < $2::timestamp`, orgID, localNow); err != nil {
		return nil, err
	}

	if err := tx.Select(&o.Methods, `
		SELECT COALESCE(bk.payment_method, 'unknown') AS method, SUM(t.price) AS amount, COUNT(*) AS tickets
		FROM tickets t
		JOIN bookings bk ON bk.id = t.booking_id
		JOIN journeys j ON j.id = t.journey_id
		WHERE j.organization_id = $1 AND t.created_at >= $2 AND t.created_at <= $3 AND `+collectedSQL+`
		GROUP BY method ORDER BY amount DESC, method`, orgID, start, now); err != nil {
		return nil, err
	}

	if err := tx.Get(&o.Tickets, `
		SELECT COUNT(*) FILTER (WHERE t.status = 'active') AS active,
			COUNT(*) FILTER (WHERE t.status = 'checked_in') AS checked_in,
			COUNT(*) FILTER (WHERE t.status = 'missed') AS missed,
			COUNT(*) FILTER (WHERE t.status IN ('cancelled', 'refunded')) AS cancelled
		FROM tickets t JOIN journeys j ON j.id = t.journey_id
		WHERE j.organization_id = $1 AND t.created_at >= $2 AND t.created_at <= $3`, orgID, start, now); err != nil {
		return nil, err
	}

	if err := tx.Select(&o.Routes, `
		SELECT r.id, r.origin, r.destination, SUM(t.price) AS amount, COUNT(*) AS tickets
		FROM tickets t
		JOIN bookings bk ON bk.id = t.booking_id
		JOIN journeys j ON j.id = t.journey_id
		JOIN routes r ON r.id = j.route_id
		WHERE j.organization_id = $1 AND t.created_at >= $2 AND t.created_at <= $3 AND `+collectedSQL+`
		GROUP BY r.id, r.origin, r.destination
		ORDER BY amount DESC, r.origin, r.destination LIMIT 5`, orgID, start, now); err != nil {
		return nil, err
	}

	if err := tx.Select(&o.Departures, `
		SELECT j.id, r.origin, r.destination, b.registration_number AS vehicle, j.vehicle_type, j.status,
			TO_CHAR(j.departure_date + j.departure_time, 'YYYY-MM-DD"T"HH24:MI') AS departs_at,
			j.departure_date + j.departure_time < $3::timestamp AS late,
			b.capacity AS seats,
			(SELECT COUNT(*) FROM tickets t WHERE t.journey_id = j.id AND `+liveTicketSQL+`) AS booked,
			(SELECT COALESCE(SUM(t.price), 0) FROM tickets t JOIN bookings bk ON bk.id = t.booking_id
				WHERE t.journey_id = j.id AND `+unpaidSQL+`) AS to_collect
		FROM journeys j
		JOIN routes r ON r.id = j.route_id
		JOIN buses b ON b.id = j.bus_id
		WHERE j.organization_id = $1 AND j.status IN ('scheduled', 'boarding') AND j.departure_date >= $2::date
		ORDER BY j.departure_date, j.departure_time, j.id LIMIT 6`, orgID, o.Today, localNow); err != nil {
		return nil, err
	}

	err := tx.Get(&o.Fleet, `
		SELECT (SELECT COUNT(*) FROM buses WHERE organization_id = $1) AS vehicles,
			(SELECT COUNT(*) FROM buses WHERE organization_id = $1 AND is_active) AS active_vehicles,
			(SELECT COUNT(*) FROM routes WHERE organization_id = $1 AND is_active) AS routes,
			(SELECT COUNT(*) FROM journeys j WHERE j.organization_id = $1 AND `+journeyOpenSQL+`) AS upcoming`, orgID)
	return o, err
}
