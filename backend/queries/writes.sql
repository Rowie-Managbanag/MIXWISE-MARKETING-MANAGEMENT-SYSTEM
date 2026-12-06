-- name: CreateEmployee :exec
INSERT INTO employees (name, role, daily_rate)
VALUES (
    sqlc.arg(name),
    sqlc.arg(role),
    sqlc.arg(daily_rate)::double precision::numeric
);

-- name: CreatePettyExpense :exec
INSERT INTO petty_expenses (location, amount, purpose, cashier_id)
VALUES (
    sqlc.arg(location),
    sqlc.arg(amount)::double precision::numeric,
    sqlc.arg(purpose),
    sqlc.arg(cashier_id)::bigint
);

-- name: CreateUser :one
INSERT INTO users (name, username, password_hash, role)
VALUES (
    sqlc.arg(name),
    sqlc.arg(username),
    sqlc.arg(password_hash),
    sqlc.arg(role)
)
RETURNING id;

-- name: CreateSupplier :one
INSERT INTO suppliers (name, contact)
VALUES (sqlc.arg(name), sqlc.arg(contact)::text)
RETURNING id;

-- name: CreateDelivery :one
INSERT INTO deliveries (
    sale_id,
    customer_name,
    destination,
    driver_name,
    status,
    dispatched_at,
    confirmed_at,
    confirmed_by
)
VALUES (
    sqlc.arg(sale_id)::bigint,
    sqlc.arg(customer_name)::text,
    sqlc.arg(destination)::text,
    sqlc.arg(driver_name)::text,
    sqlc.arg(status),
    NOW(),
    CASE WHEN sqlc.arg(status) = 'completed' THEN NOW() ELSE NULL END,
    sqlc.arg(confirmed_by)::bigint
)
RETURNING id;
