-- name: ListStockTransferItems :many
SELECT
    t.id,
    t.source_location,
    t.destination_location,
    t.status,
    requester.name AS requested_by,
    COALESCE(releaser.name, '') AS released_by,
    COALESCE(receiver.name, '') AS received_by,
    COALESCE(rejecter.name, '') AS rejected_by,
    COALESCE(t.rejection_reason, '') AS rejection_reason,
    t.requested_at,
    t.released_at,
    t.received_at,
    t.rejected_at,
    i.product_id,
    p.name AS product,
    i.quantity
FROM stock_transfers t
JOIN users requester ON requester.id = t.requested_by
LEFT JOIN users releaser ON releaser.id = t.released_by
LEFT JOIN users receiver ON receiver.id = t.received_by
LEFT JOIN users rejecter ON rejecter.id = t.rejected_by
JOIN stock_transfer_items i ON i.transfer_id = t.id
JOIN products p ON p.id = i.product_id
ORDER BY t.requested_at DESC, t.id DESC, i.id;

-- name: ListBottleReturns :many
SELECT
    br.id,
    br.location,
    COALESCE(p.name, '') AS product,
    br.quantity,
    br.deposit_amount::text AS deposit_amount,
    br.refund_amount::text AS refund_amount,
    COALESCE(br.receipt_reference, '') AS receipt_reference,
    br.created_at
FROM bottle_returns br
LEFT JOIN products p ON p.id = br.product_id
ORDER BY br.created_at DESC
LIMIT 100;
