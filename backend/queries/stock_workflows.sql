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

-- name: CreateStockTransfer :one
INSERT INTO stock_transfers (source_location, destination_location, status, requested_by)
VALUES ('warehouse', 'store', 'requested', sqlc.arg(requested_by)::bigint)
RETURNING id;

-- name: AddStockTransferItem :one
INSERT INTO stock_transfer_items (transfer_id, product_id, quantity)
SELECT sqlc.arg(transfer_id)::bigint, id, sqlc.arg(quantity)::bigint::integer
FROM products
WHERE id = sqlc.arg(product_id)::bigint
  AND active = true
RETURNING id;

-- name: GetStockTransferStatusForUpdate :one
SELECT status
FROM stock_transfers
WHERE id = sqlc.arg(id)::bigint
FOR UPDATE;

-- name: LoadStockTransferItems :many
SELECT product_id, quantity
FROM stock_transfer_items
WHERE transfer_id = sqlc.arg(transfer_id)::bigint
ORDER BY id;

-- name: ReleaseWarehouseInventory :one
UPDATE inventory
SET quantity = quantity - sqlc.arg(quantity)::bigint::integer
WHERE location = 'warehouse'
  AND product_id = sqlc.arg(product_id)::bigint
  AND quantity >= sqlc.arg(quantity)::bigint::integer
RETURNING quantity;

-- name: MarkStockTransferReleased :exec
UPDATE stock_transfers
SET status = 'released', released_by = sqlc.arg(actor_id)::bigint, released_at = NOW()
WHERE id = sqlc.arg(id)::bigint
  AND status = 'requested';

-- name: AddStoreInventory :exec
INSERT INTO inventory (location, product_id, quantity, empty_bottles)
VALUES ('store', sqlc.arg(product_id)::bigint, sqlc.arg(quantity)::bigint::integer, 0)
ON CONFLICT (location, product_id)
DO UPDATE SET quantity = inventory.quantity + EXCLUDED.quantity;

-- name: MarkStockTransferReceived :exec
UPDATE stock_transfers
SET status = 'completed', received_by = sqlc.arg(actor_id)::bigint, received_at = NOW()
WHERE id = sqlc.arg(id)::bigint
  AND status = 'released';

-- name: RejectStockTransfer :exec
UPDATE stock_transfers
SET
    status = 'rejected',
    rejected_by = sqlc.arg(actor_id)::bigint,
    rejected_at = NOW(),
    rejection_reason = sqlc.arg(reason)::text
WHERE id = sqlc.arg(id)::bigint
  AND status = 'requested';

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
