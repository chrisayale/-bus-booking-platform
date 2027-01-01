-- Multi-Vehicle Type Support: bus, moto, bateau with class system for bateau
-- PostgreSQL 16+

-- 1. Add vehicle_type to buses table
ALTER TABLE buses ADD COLUMN IF NOT EXISTS vehicle_type VARCHAR(20) NOT NULL DEFAULT 'bus'
  CHECK (vehicle_type IN ('bus', 'moto', 'bateau'));

-- 2. Add vehicle_type to journeys table (denormalized for easy filtering)
ALTER TABLE journeys ADD COLUMN IF NOT EXISTS vehicle_type VARCHAR(20) NOT NULL DEFAULT 'bus'
  CHECK (vehicle_type IN ('bus', 'moto', 'bateau'));

-- 3. Create classes table for bateau (and future bus/moto classes)
CREATE TABLE IF NOT EXISTS classes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    bus_id UUID NOT NULL REFERENCES buses(id) ON DELETE CASCADE,
    name VARCHAR(100) NOT NULL,           -- e.g., "Economy", "Business", "VIP"
    price DECIMAL(10, 2) NOT NULL CHECK (price >= 0),
    available_seats INT NOT NULL CHECK (available_seats >= 0),
    seat_configuration JSONB,             -- optional: per-class seat layout
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(bus_id, name)
);

-- 4. Add class_id to tickets (nullable for bus/moto)
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS class_id UUID REFERENCES classes(id) ON DELETE SET NULL;

-- 5. Indexes
CREATE INDEX IF NOT EXISTS idx_buses_vehicle_type ON buses(vehicle_type);
CREATE INDEX IF NOT EXISTS idx_journeys_vehicle_type ON journeys(vehicle_type);
CREATE INDEX IF NOT EXISTS idx_classes_bus ON classes(bus_id);
CREATE INDEX IF NOT EXISTS idx_tickets_class ON tickets(class_id);
