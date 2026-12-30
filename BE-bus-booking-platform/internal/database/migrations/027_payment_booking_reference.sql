-- Links an online payment to the booking it paid for, so a payment can never
-- issue tickets twice.
ALTER TABLE payments ADD COLUMN IF NOT EXISTS booking_reference VARCHAR(20);

-- Payments settled before this column existed may already have tickets. Mark them
-- so they are never processed again automatically.
UPDATE payments SET booking_reference = 'LEGACY'
WHERE status = 'SUCCESS' AND booking_reference IS NULL;
