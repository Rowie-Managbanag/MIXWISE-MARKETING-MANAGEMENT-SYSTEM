-- name: ListCashAdvances :many
SELECT
    a.id,
    e.name AS employee,
    a.amount::text AS amount,
    a.status,
    a.repaid_amount::text AS repaid_amount,
    COALESCE(requester.name, '') AS requested_by,
    COALESCE(approver.name, '') AS approved_by,
    COALESCE(disburser.name, '') AS disbursed_by,
    COALESCE(rejecter.name, '') AS rejected_by,
    COALESCE(a.disbursement_location, '') AS disbursement_location,
    COALESCE(a.requested_at, a.created_at) AS requested_at,
    a.approved_at,
    a.disbursed_at,
    a.rejected_at,
    COALESCE(a.rejection_reason, '') AS rejection_reason
FROM advances a
JOIN employees e ON e.id = a.employee_id
LEFT JOIN users requester ON requester.id = a.requested_by
LEFT JOIN users approver ON approver.id = a.approved_by
LEFT JOIN users disburser ON disburser.id = a.disbursed_by
LEFT JOIN users rejecter ON rejecter.id = a.rejected_by
ORDER BY a.created_at DESC, a.id DESC;

-- name: ListPayrollPayouts :many
SELECT
    pp.id,
    e.name AS employee,
    pp.gross_amount::text AS gross_amount,
    pp.advance_deduction::text AS advance_deduction,
    pp.net_amount::text AS net_amount,
    pp.remaining_balance::text AS remaining_balance,
    COALESCE(pp.location, '') AS location,
    pp.employee_acknowledgment,
    pp.paid_at
FROM payroll_payouts pp
JOIN employees e ON e.id = pp.employee_id
ORDER BY pp.paid_at DESC;

-- name: CreateAdvanceRequest :one
INSERT INTO advances (employee_id, amount, status, requested_by, requested_at)
SELECT id, sqlc.arg(amount_cents)::bigint::numeric / 100, 'pending', sqlc.arg(requested_by)::bigint, NOW()
FROM employees
WHERE id = sqlc.arg(employee_id)::bigint
  AND active = true
RETURNING id;

-- name: LockAdvanceStatus :one
SELECT status
FROM advances
WHERE id = sqlc.arg(id)::bigint
FOR UPDATE;

-- name: ApproveAdvance :exec
UPDATE advances
SET status = 'approved', approved_by = sqlc.arg(actor_id)::bigint, approved_at = NOW()
WHERE id = sqlc.arg(id)::bigint
  AND status = 'pending';

-- name: RejectAdvance :exec
UPDATE advances
SET
    status = 'rejected',
    rejected_by = sqlc.arg(actor_id)::bigint,
    rejected_at = NOW(),
    rejection_reason = sqlc.arg(reason)::text
WHERE id = sqlc.arg(id)::bigint
  AND status = 'pending';

-- name: GetAdvanceEmployee :one
SELECT employee_id
FROM advances
WHERE id = sqlc.arg(id)::bigint;

-- name: LockEmployeeWageBalance :one
SELECT wage_balance::text AS wage_balance
FROM employees
WHERE id = sqlc.arg(employee_id)::bigint
FOR UPDATE;

-- name: LockAdvanceAmountStatus :one
SELECT amount::text AS amount, status
FROM advances
WHERE id = sqlc.arg(id)::bigint
FOR UPDATE;

-- name: DeductAdvanceFromWageBalance :exec
UPDATE employees
SET wage_balance = wage_balance - sqlc.arg(amount_cents)::bigint::numeric / 100
WHERE id = sqlc.arg(employee_id)::bigint;

-- name: MarkAdvanceDisbursed :exec
UPDATE advances
SET status = 'disbursed',
    disbursed_by = sqlc.arg(actor_id)::bigint,
    disbursed_at = NOW(),
    disbursement_location = sqlc.arg(location)::text
WHERE id = sqlc.arg(id)::bigint
  AND status = 'approved';

-- name: LockOutstandingAdvances :many
SELECT id, amount::text AS amount, repaid_amount::text AS repaid_amount
FROM advances
WHERE employee_id = sqlc.arg(employee_id)::bigint
  AND status = 'disbursed'
ORDER BY created_at, id
FOR UPDATE;

-- name: CreatePayrollPayout :one
INSERT INTO payroll_payouts (
    employee_id, gross_amount, advance_deduction, net_amount, remaining_balance, approved_by, location,
    employee_acknowledgment
)
VALUES (
    sqlc.arg(employee_id)::bigint,
    sqlc.arg(gross_cents)::bigint::numeric / 100,
    sqlc.arg(deduction_cents)::bigint::numeric / 100,
    sqlc.arg(net_cents)::bigint::numeric / 100,
    sqlc.arg(remaining_cents)::bigint::numeric / 100,
    sqlc.arg(actor_id)::bigint,
    sqlc.arg(location)::text,
    sqlc.arg(employee_acknowledgment)::text
)
RETURNING id;

-- name: UpdateAdvanceRepayment :exec
UPDATE advances
SET repaid_amount = sqlc.arg(repaid_cents)::bigint::numeric / 100,
    status = sqlc.arg(status)::text
WHERE id = sqlc.arg(id)::bigint
  AND status = 'disbursed';

-- name: SetEmployeeWageBalance :exec
UPDATE employees
SET wage_balance = sqlc.arg(remaining_cents)::bigint::numeric / 100
WHERE id = sqlc.arg(employee_id)::bigint;
