-- 1. A cancelled or refunded ticket frees its seat so that it can be sold again.
ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_journey_id_seat_number_key;
CREATE UNIQUE INDEX IF NOT EXISTS unique_live_ticket_seat
ON tickets (journey_id, seat_number)
WHERE status NOT IN ('cancelled', 'refunded');

-- 2. classes.available_seats is now the total number of seats in the class; seats sold
-- are counted per journey. Give back the seats that earlier sales had subtracted.
UPDATE classes c
SET available_seats = GREATEST(c.available_seats, LEAST(b.capacity, c.available_seats + sold.n)),
    updated_at = NOW()
FROM buses b, (SELECT class_id, COUNT(*) AS n FROM tickets WHERE class_id IS NOT NULL GROUP BY class_id) sold
WHERE b.id = c.bus_id AND sold.class_id = c.id;
