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
    pp.paid_at
FROM payroll_payouts pp
JOIN employees e ON e.id = pp.employee_id
ORDER BY pp.paid_at DESC;
