# Mixwise Marketing Management System

Integrated sales, inventory, reconciliation, and payroll system for Mixwise Marketing.

## Stack

- React + Vite
- Go HTTP API
- PostgreSQL
- Docker Compose

## Run locally

1. Copy `.env.example` to `.env`.
2. Run `docker compose up --build`.
3. Open `http://localhost:5173`.

The backend is at `http://localhost:8080`.

## Database migrations

Docker Compose applies files in `backend/migrations` only when it initializes a new PostgreSQL data volume. For an existing database, apply each new migration explicitly. For example, in PowerShell:

```powershell
Get-Content .\backend\migrations\003_stock_transfers.sql | docker compose exec -T postgres psql -U mixwise -d mixwise
```

Replace the database user and name if they differ from the defaults in `.env`.
