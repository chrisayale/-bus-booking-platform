-- Route Vehicle Type and Class Prices for bateau
-- Allows routes to have vehicle_type (bus, moto, bateau) and per-class pricing for bateau

-- 1. Add vehicle_type to routes table
ALTER TABLE routes ADD COLUMN IF NOT EXISTS vehicle_type VARCHAR(20) NOT NULL DEFAULT 'bus'
  CHECK (vehicle_type IN ('bus', 'moto', 'bateau'));

-- 2. Create route_class_prices table for bateau routes
CREATE TABLE IF NOT EXISTS route_class_prices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    route_id UUID NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
    class_name VARCHAR(100) NOT NULL,           -- e.g., "Economy", "Business", "VIP"
    class_code VARCHAR(20) NOT NULL,            -- e.g., "ECO", "BUS", "VIP"
    price DECIMAL(10, 2) NOT NULL CHECK (price >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(route_id, class_code)
);

-- 3. Indexes
CREATE INDEX IF NOT EXISTS idx_routes_vehicle_type ON routes(vehicle_type);
CREATE INDEX IF NOT EXISTS idx_route_class_prices_route ON route_class_prices(route_id);
