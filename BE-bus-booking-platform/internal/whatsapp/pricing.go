package whatsapp

import (
	"fmt"
	"log"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/bus-booking/BE-bus-booking-platform/internal/utils"
)

// amountDue returns what the customer pays, in the chosen currency. The confirmation
// message and the FlexPay request both use it, so they follow the same rules.
func amountDue(seatPriceUSD float64, seats int, currency string) (float64, string, error) {
	total := seatPriceUSD * float64(seats)
	if total <= 0 {
		return 0, "", fmt.Errorf("prix du voyage non défini")
	}
	if currency != "CDF" {
		return total, "USD", nil
	}
	rate, err := utils.GetCurrentExchangeRate(DB)
	if err != nil {
		return 0, "", fmt.Errorf("taux de change indisponible: %w", err)
	}
	return total * rate, "CDF", nil
}

// formatPrice shows a USD price with its CDF equivalent at the administrator's rate,
// or in USD only if the rate cannot be read.
func formatPrice(usd float64) string {
	rate, err := utils.GetCurrentExchangeRate(DB)
	if err != nil {
		log.Printf("[ERROR] Taux de change indisponible : %v", err)
		return fmt.Sprintf("%.2f USD", usd)
	}
	return fmt.Sprintf("%.2f USD / %.0f CDF", usd, usd*rate)
}

// journeyPriceLabel shows the seat price, or the cheapest class for a boat.
func journeyPriceLabel(r JourneyResult) string {
	if len(r.Classes) > 0 {
		return "à partir de " + formatPrice(r.Price)
	}
	return formatPrice(r.Price)
}

// checkSeatsAvailable tells whether seats can still be sold on a journey. It runs before
// any payment, with the same limits as the ticket creation that follows it.
func checkSeatsAvailable(journeyID, classID string, seats int) error {
	var j struct {
		Open        bool   `db:"open"`
		VehicleType string `db:"vehicle_type"`
		Remaining   int    `db:"remaining"`
	}
	if err := DB.Get(&j, `
		SELECT j.status IN ('scheduled', 'boarding') AND j.departure_date + j.departure_time > $2::timestamp AS open,
			j.vehicle_type,
			b.capacity - (SELECT COUNT(*) FROM tickets t
				WHERE t.journey_id = j.id AND t.status IN ('active', 'checked_in')) AS remaining
		FROM journeys j JOIN buses b ON b.id = j.bus_id
		WHERE j.id = $1`, journeyID, localNow()); err != nil {
		log.Printf("[ERROR] Places du voyage %s illisibles : %v", journeyID, err)
		return fmt.Errorf("impossible de vérifier les places disponibles")
	}
	if !j.Open {
		return fmt.Errorf("ce voyage n'est plus ouvert à la réservation")
	}
	if j.VehicleType == "bateau" {
		class, err := models.JourneyClass(DB, journeyID, classID)
		if err != nil {
			log.Printf("[ERROR] Classe %q du voyage %s : %v", classID, journeyID, err)
			return fmt.Errorf("la classe choisie n'est plus disponible")
		}
		j.Remaining = min(j.Remaining, class.AvailableSeats)
	}
	if j.Remaining < seats {
		return fmt.Errorf("places insuffisantes (disponibles : %d)", max(j.Remaining, 0))
	}
	return nil
}
