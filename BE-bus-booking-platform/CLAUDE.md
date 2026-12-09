# Bus Booking Platform - Claude Code Guidelines

## Project Overview
This is a bus booking platform with a backend (BE-bus-booking-platform) and frontend (FE-bus-booking-platform).

## Running the Project

### Backend (Go)
1. Navigate to the backend directory:
   ```bash
   cd BE-bus-booking-platform
   ```
2. Install dependencies:
   ```bash
   go mod tidy
   ```
3. Run the application:
   ```bash
   go run ./cmd/api
   ```
4. The API will be available at http://localhost:8080

### Frontend (React)
1. Navigate to the frontend directory:
   ```bash
   cd FE-bus-booking-platform
   ```
2. Install dependencies:
   ```bash
   npm install
   ```
3. Start the development server:
   ```bash
   npm start
   ```
4. The frontend will be available at http://localhost:3000

## Important Notes

### WhatsApp Handler Fix
The syntax error in `internal/whatsapp/handler.go` (unexpected EOF at line 530) has been fixed by:
- Adding the missing `StepFlexPayPhoneInput` case to the switch statement in the `process()` function
- Removing the unreachable `StepPhonePaymentChoice` and `StepPaymentProcessing` cases
- Updating the `StepCurrencyChoice` case to transition to `StepFlexPayPhoneInput`
- The `StepFlexPayPhoneInput` case now contains the payment processing logic as specified in the fix requirements

### Source of Truth
The corrected `internal/whatsapp/handler.go` file is the authoritative source for the WhatsApp handler implementation. All references to the payment flow should be based on this file.

### Environment
- Go version: 1.20+
- Node.js version: 18+
- Dependencies are managed via go.mod and package.json

## Troubleshooting
If you encounter build errors:
1. Run `go mod tidy` in the backend directory
2. Run `npm install` in the frontend directory
3. Ensure environment variables are set (copy from .env.example if needed)

---

## 🚀 Production Deployment Rules (MANDATORY)

### Server Access
- **SSH Alias**: Configure `~/.ssh/config` with `Host guv-prod` → `95.216.18.142` (user: root)
- **Deploy Directory**: `/opt/guv` (persistent volumes, backups, config)
- **Project Path**: `/opt/guv/bus-booking-platform`

### Critical Rules - NEVER VIOLATE
1. **NEVER overwrite `.env` on server without explicit user confirmation**
   - The deploy script creates `.env` from template ONLY if missing
   - User MUST edit `/opt/guv/.env` with real secrets before first deploy

2. **NEVER destroy database/volumes without explicit user confirmation**
   - No `docker compose down -v` in automated scripts
   - No `DROP DATABASE` or `rm -rf /opt/guv/data/postgres`
   - Restore operations require typing `RESTORE` (not just yes/no)

3. **NEVER run destructive commands without backup first**
   - `backup-restore.sh restore` auto-creates safety backup
   - Manual operations: run `./backup-restore.sh backup` first

4. **Secrets management**
   - `.env` is in `.gitignore` - never commit real secrets
   - Use `.env.production.example` as template only
   - Generate `QR_TOKEN` with: `openssl rand -hex 32`
   - Generate `JWT_SECRET` with: `openssl rand -base64 64`

5. **QR Code endpoint protection**
   - `/api/whatsapp/qr` requires `X-QR-Token: <QR_TOKEN>` header
   - Token defined in `.env` as `QR_TOKEN`
   - Webhooks (`/api/payments/flexpay/*`, `/api/whatsapp/webhook*`) remain public

### Deployment Commands
```bash
# Local verification (always run first)
cd BE-bus-booking-platform
go build ./...

# Deploy (from local machine)
./deploy.sh

# Verify after deploy
./verify-deployment.sh

# Backup (run regularly via cron)
./backup-restore.sh backup

# Restore (requires typing RESTORE)
./backup-restore.sh restore /opt/guv/backups/manifest_20261208_120000.txt
```

### Directory Structure on Server
```
/opt/guv/
├── .env                          # Production secrets (NEVER overwrite)
├── docker-compose.prod.yml       # Production compose file
├── Caddyfile                     # Reverse proxy config
├── data/
│   ├── postgres/                 # PostgreSQL data (UID 999)
│   └── whatsapp/                 # WhatsApp session store
├── backups/                      # Automated backups
│   ├── db_YYYYMMDD_HHMMSS.sql.gz
│   ├── whatsapp_YYYYMMDD_HHMMSS.tar.gz
│   ├── env_YYYYMMDD_HHMMSS.bak
│   └── manifest_YYYYMMDD_HHMMSS.txt
└── bus-booking-platform/         # Git repo (cloned)
    └── BE-bus-booking-platform/
```

### Health Checks
- **Caddy**: Automatic (manages certs)
- **PostgreSQL**: `pg_isready` every 10s
- **API**: `GET /health` every 30s
- **Frontend**: `GET /health` every 30s

### Ports Exposed
- **80/443** → Caddy only (HTTPS termination)
- **NO direct exposure** of PostgreSQL (5432), API (8080), Frontend (80)

### Domains
- **Frontend**: https://guv.kivugreen.cd
- **Backend/API/WhatsApp**: https://guv-api.kivugreen.cd
- **WhatsApp QR**: https://guv-api.kivugreen.cd/api/whatsapp/qr (requires X-QR-Token)