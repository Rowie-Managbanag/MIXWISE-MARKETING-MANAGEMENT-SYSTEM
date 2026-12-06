-- name: ListEmployees :many
SELECT
    id,
    name,
    role,
    daily_rate::double precision AS daily_rate,
    wage_balance::double precision AS wage_balance,
    active
FROM employees
ORDER BY name;

-- name: ListRecentExpenses :many
SELECT
    id,
    location,
    amount::double precision AS amount,
    purpose,
    created_at
FROM petty_expenses
ORDER BY created_at DESC
LIMIT 100;

-- name: ListUsers :many
SELECT id, name, username, role, active
FROM users
ORDER BY name;

-- name: ListAttendance :many
SELECT
    a.id,
    e.name AS employee,
    a.work_date::text AS work_date,
    a.time_in,
    a.time_out,
    a.half_day,
    a.net_wage::double precision AS net_wage
FROM attendance a
JOIN employees e ON e.id = a.employee_id
ORDER BY a.work_date DESC, a.time_in DESC
LIMIT 100;

-- name: ListActiveCustomers :many
SELECT
    id,
    name,
    COALESCE(phone, '') AS phone,
    suki_discount::double precision AS suki_discount,
    suki_status,
    active
FROM customers
WHERE active = true
ORDER BY name;

-- name: ListSuppliers :many
SELECT id, name, COALESCE(contact, '') AS contact
FROM suppliers
ORDER BY name;
