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

-- name: UpdateSupplier :execrows
UPDATE suppliers
SET name = sqlc.arg(name)::text,
    contact = sqlc.arg(contact)::text
WHERE id = sqlc.arg(id)::bigint;

-- name: CreateDelivery :one
INSERT INTO deliveries (
    sale_id,
    customer_name,
    destination,
    driver_name
)
SELECT
    sales.id,
    sqlc.arg(customer_name)::text,
    sqlc.arg(destination)::text,
    sqlc.arg(driver_name)::text
FROM sales
WHERE sales.id = sqlc.arg(sale_id)::bigint
  AND sales.status = 'completed'
RETURNING id;

-- name: UpdateDeliveryStatus :one
UPDATE deliveries
SET
    status = sqlc.arg(status)::text,
    dispatched_at = CASE
        WHEN sqlc.arg(status) = 'dispatched' THEN NOW()
        ELSE dispatched_at
    END,
    confirmed_at = CASE
        WHEN sqlc.arg(status) = 'completed' THEN NOW()
        ELSE confirmed_at
    END,
    confirmed_by = CASE
        WHEN sqlc.arg(status) = 'completed' THEN sqlc.arg(confirmed_by)::bigint
        ELSE confirmed_by
    END
WHERE id = sqlc.arg(id)::bigint
  AND (
      (status = 'pending' AND sqlc.arg(status) = 'dispatched')
      OR (status = 'dispatched' AND sqlc.arg(status) = 'completed')
  )
RETURNING id;

-- name: EnsureOwner :exec
INSERT INTO users (name, username, password_hash, role)
VALUES ('System Owner', 'owner', sqlc.arg(password_hash), 'owner')
ON CONFLICT (username) DO UPDATE SET password_hash = EXCLUDED.password_hash;

-- name: CreateAuditLog :exec
INSERT INTO audit_logs (actor_id, action, entity_type, entity_id, details)
VALUES (
    sqlc.arg(actor_id)::bigint,
    sqlc.arg(action),
    sqlc.arg(entity_type),
    sqlc.arg(entity_id)::bigint,
    sqlc.arg(details)::text
);

-- name: RecordAttendance :exec
INSERT INTO attendance (employee_id, work_date, time_in)
VALUES (sqlc.arg(employee_id)::bigint, CURRENT_DATE, NOW())
ON CONFLICT (employee_id, work_date)
DO UPDATE SET time_in = COALESCE(attendance.time_in, EXCLUDED.time_in);

-- name: CloseAttendance :one
UPDATE attendance a
SET time_out = NOW(),
    half_day = sqlc.arg(half_day)::boolean,
    net_wage = e.daily_rate * CASE WHEN sqlc.arg(half_day)::boolean THEN 0.5 ELSE 1 END
FROM employees e
WHERE a.employee_id = e.id
  AND a.employee_id = sqlc.arg(employee_id)::bigint
  AND a.work_date = CURRENT_DATE
  AND a.time_out IS NULL
RETURNING a.net_wage::text AS net_wage;

-- name: AddAttendanceWageBalance :exec
UPDATE employees
SET wage_balance = wage_balance + sqlc.arg(amount_cents)::bigint::numeric / 100
WHERE id = sqlc.arg(employee_id)::bigint;

-- name: UpdateUserRole :exec
UPDATE users
SET role = sqlc.arg(role)
WHERE id = sqlc.arg(id);

-- name: UpdateUserActive :exec
UPDATE users
SET active = sqlc.arg(active)
WHERE id = sqlc.arg(id);

-- name: CreateCustomer :one
INSERT INTO customers (name, phone, suki_discount, suki_status)
VALUES (
    sqlc.arg(name),
    sqlc.arg(phone)::text,
    sqlc.arg(suki_discount)::double precision::numeric,
    sqlc.arg(suki_status)::text
)
RETURNING id;

-- name: UpdateCustomerSuki :one
UPDATE customers
SET
    suki_discount = sqlc.arg(suki_discount)::double precision::numeric,
    suki_status = sqlc.arg(suki_status)::text
WHERE id = sqlc.arg(id)::bigint
RETURNING id;

-- name: GetTodayLocationSales :one
SELECT COALESCE(SUM(total), 0)::double precision AS total
FROM sales
WHERE location = sqlc.arg(location)
  AND created_at::date = CURRENT_DATE;

-- name: GetTodayLocationExpenses :one
SELECT COALESCE(SUM(amount), 0)::double precision AS total
FROM petty_expenses
WHERE location = sqlc.arg(location)
  AND created_at::date = CURRENT_DATE;

-- name: GetTodayExpectedCash :one
SELECT (
    COALESCE((SELECT SUM(total) FROM sales
        WHERE location = sqlc.arg(location)::text AND created_at::date = CURRENT_DATE), 0)
    - COALESCE((SELECT SUM(amount) FROM petty_expenses
        WHERE location = sqlc.arg(location)::text AND created_at::date = CURRENT_DATE), 0)
    - COALESCE((SELECT SUM(refund_amount) FROM bottle_returns
        WHERE location = sqlc.arg(location)::text AND created_at::date = CURRENT_DATE), 0)
    - COALESCE((SELECT SUM(amount) FROM advances
        WHERE disbursement_location = sqlc.arg(location)::text AND disbursed_at::date = CURRENT_DATE), 0)
    - COALESCE((SELECT SUM(net_amount) FROM payroll_payouts
        WHERE location = sqlc.arg(location)::text AND paid_at::date = CURRENT_DATE), 0)
)::double precision AS expected_cash;

-- name: CreateShiftRecord :one
INSERT INTO shift_records (
    location,
    cashier_id,
    expected_cash,
    actual_cash,
    status,
    cash_discrepancy,
    inventory_discrepancy,
    cash_counts,
    closed_at
)
VALUES (
    sqlc.arg(location),
    sqlc.arg(cashier_id)::bigint,
    sqlc.arg(expected_cash)::double precision::numeric,
    sqlc.arg(actual_cash)::double precision::numeric,
    sqlc.arg(status),
    sqlc.arg(cash_discrepancy)::double precision::numeric,
    sqlc.arg(inventory_discrepancy)::double precision::numeric,
    sqlc.arg(cash_counts)::jsonb,
    NOW()
)
RETURNING id;

-- name: RecordOwnerShiftCashAudit :one
UPDATE shift_records
SET owner_actual_cash = sqlc.arg(owner_actual_cash)::double precision::numeric,
    owner_cash_discrepancy = sqlc.arg(owner_actual_cash)::double precision::numeric - expected_cash,
    owner_cash_counts = sqlc.arg(owner_cash_counts)::jsonb,
    owner_audited_by = sqlc.arg(owner_audited_by)::bigint,
    owner_audited_at = NOW()
WHERE id = sqlc.arg(id)::bigint
  AND status = 'closed'
RETURNING expected_cash::double precision AS expected_cash,
          owner_actual_cash::double precision AS actual_cash,
          owner_cash_discrepancy::double precision AS discrepancy;

-- name: CreateCashDrawerAudit :one
INSERT INTO cash_drawer_audits (
    location,
    expected_cash,
    actual_cash,
    cash_discrepancy,
    cash_counts,
    audited_by
)
VALUES (
    sqlc.arg(location)::text,
    sqlc.arg(expected_cash)::double precision::numeric,
    sqlc.arg(actual_cash)::double precision::numeric,
    sqlc.arg(cash_discrepancy)::double precision::numeric,
    sqlc.arg(cash_counts)::jsonb,
    sqlc.arg(audited_by)::bigint
)
RETURNING id;

-- name: UpsertSupplierProductPrice :one
INSERT INTO supplier_product_prices (
    supplier_id,
    product_id,
    unit_cost,
    updated_by
)
SELECT
    s.id,
    p.id,
    sqlc.arg(unit_cost)::double precision::numeric,
    sqlc.arg(updated_by)::bigint
FROM suppliers s
CROSS JOIN products p
WHERE s.id = sqlc.arg(supplier_id)::bigint
  AND p.id = sqlc.arg(product_id)::bigint
ON CONFLICT (supplier_id, product_id)
DO UPDATE SET
    unit_cost = EXCLUDED.unit_cost,
    updated_by = EXCLUDED.updated_by,
    updated_at = NOW()
RETURNING supplier_id;

-- name: CreatePurchaseOrder :one
INSERT INTO purchase_orders (
    supplier_id,
    status,
    total_cost,
    created_by
)
VALUES (
    sqlc.arg(supplier_id)::bigint,
    'awaiting_approval',
    0,
    sqlc.arg(created_by)::bigint
)
RETURNING id;

-- name: ApprovePurchaseOrder :execrows
UPDATE purchase_orders
SET status = 'approved'
WHERE id = sqlc.arg(id)::bigint
  AND status = 'awaiting_approval';

-- name: GetPurchaseOrderForUpdate :one
SELECT id, COALESCE(supplier_id, 0)::bigint AS supplier_id, status
FROM purchase_orders
WHERE id = sqlc.arg(id)::bigint
FOR UPDATE;

-- name: CompletePurchaseOrder :execrows
UPDATE purchase_orders
SET receipt_reference = sqlc.arg(receipt_reference)::text,
    status = 'completed',
    total_cost = sqlc.arg(total_cost)::double precision::numeric,
    discrepancy = sqlc.arg(discrepancy)::text,
    supplier_receipt_date = sqlc.arg(receipt_date)::text::date,
    received_at = NOW()
WHERE id = sqlc.arg(id)::bigint
  AND status = 'approved';

-- name: LockPurchaseReceiptReference :exec
SELECT pg_advisory_xact_lock(
    hashtext('mixwise.purchase_receipt'),
    hashtext(lower(btrim(sqlc.arg(receipt_reference)::text)))
);

-- name: ListPurchaseOrderItems :many
SELECT
    poi.id,
    poi.purchase_order_id,
    poi.product_id,
    p.name AS product,
    poi.ordered_quantity,
    poi.receipt_quantity,
    poi.received_quantity,
    poi.damaged_quantity,
    poi.unit_cost::double precision AS unit_cost
FROM purchase_order_items poi
JOIN products p ON p.id = poi.product_id
ORDER BY poi.id;

-- name: GetPurchaseOrderItemsByID :many
SELECT
    id,
    purchase_order_id,
    product_id,
    ordered_quantity,
    receipt_quantity,
    received_quantity,
    damaged_quantity,
    unit_cost::double precision AS unit_cost
FROM purchase_order_items
WHERE purchase_order_id = sqlc.arg(purchase_order_id)::bigint
ORDER BY id;

-- name: UpdatePurchaseOrderItemReceipt :execrows
UPDATE purchase_order_items
SET receipt_quantity = sqlc.arg(receipt_quantity)::bigint::integer,
    received_quantity = sqlc.arg(received_quantity)::bigint::integer,
    damaged_quantity = sqlc.arg(damaged_quantity)::bigint::integer,
    unit_cost = sqlc.arg(unit_cost)::double precision::numeric
WHERE id = sqlc.arg(id)::bigint
  AND purchase_order_id = sqlc.arg(purchase_order_id)::bigint;

-- name: PurchaseReceiptReferenceExists :one
SELECT EXISTS (
    SELECT 1
    FROM purchase_orders
    WHERE receipt_reference IS NOT NULL
      AND lower(btrim(receipt_reference)) = lower(btrim(sqlc.arg(receipt_reference)::text))
);

-- name: CreatePurchaseOrderItem :exec
INSERT INTO purchase_order_items (
    purchase_order_id,
    product_id,
    ordered_quantity,
    receipt_quantity,
    received_quantity,
    damaged_quantity,
    unit_cost
)
VALUES (
    sqlc.arg(purchase_order_id)::bigint,
    sqlc.arg(product_id)::bigint,
    sqlc.arg(ordered_quantity)::bigint::integer,
    0,
    sqlc.arg(received_quantity)::bigint::integer,
    sqlc.arg(damaged_quantity)::bigint::integer,
    sqlc.arg(unit_cost)::double precision::numeric
);

-- name: AddWarehouseInventory :exec
INSERT INTO inventory (location, product_id, quantity, empty_bottles)
VALUES ('warehouse', sqlc.arg(product_id)::bigint, sqlc.arg(quantity)::bigint::integer, 0)
ON CONFLICT (location, product_id)
DO UPDATE SET quantity = inventory.quantity + EXCLUDED.quantity;

-- name: CreatePurchaseDamageRecord :exec
INSERT INTO damaged_stock (location, product_id, quantity, reason, absorbed_cost, recorded_by)
VALUES (
    'warehouse',
    sqlc.arg(product_id)::bigint,
    sqlc.arg(quantity)::bigint::integer,
    'delivery damage',
    sqlc.arg(absorbed_cost)::double precision::numeric,
    sqlc.arg(recorded_by)::bigint
);

-- name: CreateStockTransaction :exec
INSERT INTO stock_transactions (
    location,
    product_id,
    type,
    quantity,
    reference,
    unit_cost,
    created_by
)
VALUES (
    sqlc.arg(location),
    sqlc.arg(product_id)::bigint,
    sqlc.arg(transaction_type),
    sqlc.arg(quantity)::bigint::integer,
    sqlc.arg(reference)::text,
    sqlc.narg(unit_cost)::double precision::numeric,
    sqlc.narg(created_by)::bigint
);

-- name: AdjustInventoryForDamage :execrows
UPDATE inventory
SET quantity = GREATEST(quantity - sqlc.arg(quantity)::bigint::integer, 0)
WHERE location = sqlc.arg(location)
  AND product_id = sqlc.arg(product_id)::bigint;

-- name: CreateDamagedStock :one
INSERT INTO damaged_stock (
    location,
    product_id,
    quantity,
    reason,
    absorbed_cost,
    recorded_by
)
VALUES (
    sqlc.arg(location),
    sqlc.arg(product_id)::bigint,
    sqlc.arg(quantity)::bigint::integer,
    sqlc.arg(reason)::text,
    sqlc.arg(absorbed_cost)::double precision::numeric,
    sqlc.arg(recorded_by)::bigint
)
RETURNING id;
