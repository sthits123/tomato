# Tomato delivery backend

Go HTTP API backed by PostgreSQL. Migrations run automatically at startup.
OpenAPI YAML is served at `GET /docs`.

## Run

Copy `.env.example` to `.env` and set `DATABASE_URL`, `JWT_SECRET`,
`PAYMENT_WEBHOOK_SECRET`, and `REDIS_URL`. Redis defaults to
`redis://localhost:6379/0`. The provided webhook test secret is
`whsec_aiopen_r2_test`. `ASSIGNMENT_RADIUS_KM` defaults to 10. Set
`ENABLE_EVAL_ACTORS=true` only in evaluation deployments to enable its actor
factory route.

Start the backend from this directory:

```sh
go run ./cmd/tomato
```

## Auth and errors

`POST /v1/auth/register` creates customer, restaurant, or rider users;
`POST /v1/auth/login` returns a JWT. Admin accounts must be provisioned
separately. Protected routes enforce JWT role and ownership checks.

All API errors use `{"error":{"code":"...","message":"..."}}`. Input
errors can include `details` entries with `field`, `tag`, and `value`.

## Order and delivery flow

1. A customer posts to `POST /api/orders` with an `Idempotency-Key`, a
   `restaurant_id`, and 1–50 items. Each item has `name`, `quantity` (1–100),
   and `price` (1–10,000,000 paise). The server calculates `total`; new orders
   start `PLACED` and unpaid. Optional `delivery_location` accepts latitude
   and longitude. Replaying the same customer/key/body returns the original
   order; reusing the key with different content returns `422`.
2. A signed `payment.succeeded` webhook at `POST /api/payments/webhook` marks
   payment complete. Restaurant owners can then advance the order to
   `ACCEPTED` and `READY` using `POST /api/orders/{id}/status`.
3. Rider location pings update the rider row in PostgreSQL and a Redis GEO
   index; each Redis heartbeat expires after 60 seconds. When the order is
   `READY`, dispatch queries Redis GEO for nearby riders, then checks current
   capacity under PostgreSQL row locks. Riders must have pinged within 60 seconds and have enough
   capacity. Offers expire after 30 seconds, then dispatch tries the next
   eligible rider. The dispatcher and acceptance transaction lock the order;
   the database also enforces one pending and one accepted offer per order.
4. Riders send latest-location pings to `POST /api/riders/{id}/location` and
   accept with `POST /api/riders/{id}/offers/{offerId}/accept`. The rider
   advances the order through `PICKED_UP` and `DELIVERED`.
5. Customers, the owning restaurant, the assigned rider, and admins can read
   permitted orders with `GET /api/orders/{id}`. `GET /api/orders/{id}/track`
   streams status, latest rider location, and updated ETA as SSE.

Restaurant rows must be owned by a user with the restaurant role. The
evaluation actor endpoint below provisions restaurants and their owners for
tests.

## Evaluation hooks

With `ENABLE_EVAL_ACTORS=true`, `POST /api/eval/actors` accepts
`{"riders":n,"restaurants":n,"customers":n,"near":{"lat":0,"lng":0},"rider_capacity":2}`
and returns riders as `{id,token,capacity}`, restaurants as `{id,token}`, and
customers as `{id,token}`. `GET /api/riders/{id}/offers` returns
`{"offers":[{"offer_id":1,"order_id":1}]}` for that rider.

The payment webhook accepts
`{"id":"evt-1","type":"payment.succeeded","data":{"order_id":1,"amount":30000}}`.
Its `X-Signature` header is `t=<unix seconds>,v1=<hex HMAC-SHA256(secret,
"<t>.<raw body>")>`. Sign the exact raw request body. Old timestamps and
replayed event IDs are rejected.

## Remaining scope

AI support (`POST /api/support/ask`) is deferred until the rest of the delivery
flow is ready, as requested. No model provider has been configured yet.
