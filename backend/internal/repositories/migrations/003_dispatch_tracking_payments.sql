ALTER TABLE restaurants
    ADD COLUMN latitude DOUBLE PRECISION NOT NULL DEFAULT 0
        CHECK (latitude BETWEEN -90 AND 90),
    ADD COLUMN longitude DOUBLE PRECISION NOT NULL DEFAULT 0
        CHECK (longitude BETWEEN -180 AND 180);

ALTER TABLE orders
    ADD COLUMN rider_id BIGINT REFERENCES riders(id),
    ADD COLUMN delivery_latitude DOUBLE PRECISION
        CHECK (delivery_latitude BETWEEN -90 AND 90),
    ADD COLUMN delivery_longitude DOUBLE PRECISION
        CHECK (delivery_longitude BETWEEN -180 AND 180);

CREATE INDEX riders_active_location_freshness_idx
    ON riders (location_updated_at) WHERE active = TRUE;

CREATE TABLE rider_offers (
    id BIGSERIAL PRIMARY KEY,
    order_id BIGINT NOT NULL REFERENCES orders(id),
    rider_id BIGINT NOT NULL REFERENCES riders(id),
    status TEXT NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'ACCEPTED', 'EXPIRED')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    accepted_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX rider_offers_one_pending_per_order_idx
    ON rider_offers (order_id) WHERE status = 'PENDING';
CREATE UNIQUE INDEX rider_offers_one_accepted_per_order_idx
    ON rider_offers (order_id) WHERE status = 'ACCEPTED';
CREATE INDEX rider_offers_pending_by_rider_idx
    ON rider_offers (rider_id, expires_at) WHERE status = 'PENDING';

CREATE TABLE payment_events (
    event_id TEXT PRIMARY KEY,
    order_id BIGINT NOT NULL REFERENCES orders(id),
    amount BIGINT NOT NULL CHECK (amount >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
