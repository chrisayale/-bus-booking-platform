-- Journey Class Prices for bateau (and future bus/moto classes)
-- Allows setting per-class prices for each journey (overriding default class prices)

CREATE TABLE IF NOT EXISTS journey_class_prices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    journey_id UUID NOT NULL REFERENCES journeys(id) ON DELETE CASCADE,
    class_id UUID NOT NULL REFERENCES classes(id) ON DELETE CASCADE,
    price DECIMAL(10, 2) NOT NULL CHECK (price >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(journey_id, class_id)
);

CREATE INDEX IF NOT EXISTS idx_journey_class_prices_journey ON journey_class_prices(journey_id);
CREATE INDEX IF NOT EXISTS idx_journey_class_prices_class ON journey_class_prices(class_id);
