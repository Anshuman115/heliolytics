-- The strap sends 255 for a night without an HRV value. It is stored as NULL.
ALTER TABLE strap_readiness ALTER COLUMN sleep_hrv_ms DROP NOT NULL;
