# Mixwise Marketing Management System

Integrated sales, inventory, reconciliation, and payroll system for Mixwise Marketing.

## Stack

- Next.js App Router with TypeScript client screens, Tailwind CSS, and shadcn/ui setup
- Gin-routed Go API with SQLC-generated authentication, product, dashboard, operational list, filtered report, and workflow queries; sales, purchase receiving, stock transfers, receipt-validated bottle returns, damaged-stock adjustments, cash-advance decisions, payroll repayment, and attendance clock-out use SQLC queries bound to their existing transactions
- Sales provide an itemized receipt with stored prices and sale totals that cashiers can print after checkout
- Wholesale Suki discounts stay at standard pricing while pending; only owner-approved tiers are applied
- PostgreSQL
- Docker Compose

## SQLC query generation

From `backend`, run `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.29.0 generate`. Keep SQL definitions in `queries` and generated Go code in `internal/db`.

From `frontend`, run `npm run typecheck` to validate the TypeScript application.

## Run locally

1. Copy `.env.example` to `.env`.
2. Run `docker compose up --build`.
3. Open `http://localhost:3000`.

The backend is at `http://localhost:8080`.

## Database migrations

Docker Compose applies files in `backend/migrations` only when it initializes a new PostgreSQL data volume. For an existing database, apply each new migration explicitly. For example, in PowerShell:

```powershell
Get-Content .\backend\migrations\003_stock_transfers.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\004_cash_advance_approval.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\005_bottle_return_receipt.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\006_shift_cash_reconciliation.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\007_inventory_count_audits.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\008_suki_approval.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\009_purchase_receipt_quantity.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\010_purchase_order_approval.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\011_owner_shift_cash_audits.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\012_supplier_product_prices.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\013_bottle_movement_stock_ledger.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
Get-Content .\backend\migrations\014_active_cash_audits_and_payout_acknowledgment.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
```

Replace the database user and name if they differ from the defaults in `.env`.
Migration `004_cash_advance_approval.sql` preserves legacy advance records and rebuilds each wage balance from recorded attendance, advances, and net salary payouts.
Migration `006_shift_cash_reconciliation.sql` records the location of advance/payroll cash disbursements and denomination counts for shift close; legacy advance and payroll disbursements remain location-unknown and are not attributed to either drawer.
Migration `007_inventory_count_audits.sql` creates the audit history for owner-recorded physical stock counts; recorded quantities are compared with system stock without automatically changing inventory.
Migration `008_suki_approval.sql` adds owner approval for Suki discounts, preserves existing valid discounts as approved, and normalizes legacy discounts outside the 0–100% range to standard pricing.
Migration `009_purchase_receipt_quantity.sql` stores the supplier receipt date and quantity separately from the purchase order and physical count, and backfills existing completed stock-ins.
Migration `010_purchase_order_approval.sql` moves existing pending purchase orders into the Owner approval state.
Migration `011_owner_shift_cash_audits.sql` stores the Owner's independent cash recount, denomination counts, discrepancy, auditor, and audit timestamp for closed shifts.
Migration `012_supplier_product_prices.sql` stores each supplier's capital price by product; the Owner can maintain the prices, and matching prices prefill purchase-order estimates.
Migration `013_bottle_movement_stock_ledger.sql` backfills returned-bottle movements into the stock transaction ledger; new exchanges and receipt-verified bottle refunds are logged with the associated product and location.
Migration `014_active_cash_audits_and_payout_acknowledgment.sql` adds owner-only independent cash drawer audits and stores employee initials/acknowledgment with each new payroll payout.
The Owner can review the latest 250 inventory movements in Operations → Stock ledger, including sale stock reductions, transfers, supplier receipts, damages, and bottle movements.
Shift close records can be viewed as printable reports or exported individually as CSV. Owners can also record independent cash counts without closing a shift; expected cash uses the current day's recorded sales, expenses, refunds, advances, and payroll, and excludes any opening float.

Payroll displays recent attendance with time-in/out, worked hours, half-day status, and earned wages for review.
Only the Owner creates employee profiles; the Owner and cashiers can record their attendance.

For wholesale sales, an approved Suki discount supplies the default unit price. Warehouse cashiers can optionally adjust that price up to the standard wholesale price, but cannot go below the owner-approved discount floor; the actual price and discount are recorded on the sale and receipt.
If a requested quantity exceeds stock, checkout returns the available quantity so the cashier can revise the order before submitting again.

Wholesale deliveries are created against a completed sale in `pending` status, must be dispatched before completion, and record dispatch and confirmation timestamps. Warehouse staff record the driver's delivery confirmation.

Cash advances move through `pending`, `approved`, `disbursed`, and `deducted` (or `rejected`) states. Only owners approve or reject requests; an authorized cashier records disbursement. Disbursement reduces the employee's wage balance, and payroll repays disbursed advances oldest first while carrying any remaining wage or advance balance forward.
Salary payout entry requires the employee's initials or acknowledgment, which is retained in payout history; have the employee enter it at the time of payment.

Bottle refunds require a completed sale ID (the receipt ID) and a product from that sale. The backend checks the unreturned quantity, derives the refund from the bottle-deposit amount recorded on the sale item, and records the returned empties at the sale location. Migration 005 seeds the new per-item deposit field on legacy sales from current product settings; new sales capture the exact deposit at sale time.

Warehouse cashiers can create multi-item purchase orders with planned quantities. The Owner must approve restocking before the warehouse cashier can complete stock-in when the supplier delivery arrives. Receiving records the supplier receipt date and reference, and stores the ordered quantity, supplier receipt quantity, and physical count separately; it requires acknowledgment of differences and prevents reuse of a receipt reference. The discrepancy and full received batch cost are retained, including the cost of damaged units; sellable inventory excludes those damaged units.

After checkout, the sales screen displays an itemized receipt with the sale timestamp, products, prices, discounts, bottle deposits, location, and wholesale customer when applicable. Cashiers can print the receipt without printing the rest of the application.
The Owner can independently recount a closed shift's cash, review the denomination counts and discrepancy against expected cash, and repeat the audit if needed; cashier close counts remain unchanged.

Owner reports can be filtered by inclusive start/end dates and location, then exported as CSV or printed. They include fast- and slow-moving product views, including products with zero sales in the selected period. Payroll costs are not assigned to a location in reports, so location-filtered reports do not calculate estimated profit.
The estimated operating profit report subtracts purchase spending, accrued attendance wages, and petty expenses from product revenue. Bottle deposits and refunds are reported separately, and purchase spending is only an estimate of cost (not sale-level cost of goods sold).
