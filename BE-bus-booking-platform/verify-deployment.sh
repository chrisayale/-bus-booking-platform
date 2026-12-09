#!/bin/bash
# ============================================
# GUV Production Deployment Verification Script
# Uses SSH alias 'guv-prod' from ~/.ssh/config
# ============================================

set -euo pipefail

SSH_HOST="guv-prod"
DEPLOY_DIR="/opt/guv"
BE_DIR="${DEPLOY_DIR}/bus-booking-platform/BE-bus-booking-platform"

GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
NC='\033[0m'

echo -e "${YELLOW}Verifying GUV deployment on ${SSH_HOST}...${NC}\n"

# 1. Check Docker services
echo "1. Checking Docker services..."
ssh ${SSH_HOST} << 'EOF'
    cd /opt/guv/bus-booking-platform/BE-bus-booking-platform
    docker compose -f docker-compose.prod.yml ps --format "table {{.Name}}\t{{.Status}}\t{{.Ports}}"
EOF

# 2. Check Caddy certificates
echo -e "\n2. Checking Caddy certificates..."
ssh ${SSH_HOST} << 'EOF'
    docker logs be-bus-booking-platform-caddy-1 2>&1 | tail -20
EOF

# 3. Test HTTPS endpoints
echo -e "\n3. Testing HTTPS endpoints..."

echo "Frontend (guv.kivugreen.cd):"
curl -sI https://guv.kivugreen.cd | head -1

echo "Backend Health (guv-api.kivugreen.cd/health):"
curl -sI https://guv-api.kivugreen.cd/health | head -1

# Test WhatsApp QR with token from server's .env
echo "WhatsApp QR (guv-api.kivugreen.cd/api/whatsapp/qr):"
QR_TOKEN=$(ssh ${SSH_HOST} "grep '^QR_TOKEN=' /opt/guv/.env | cut -d'=' -f2-")
if [ -n "$QR_TOKEN" ] && [ "$QR_TOKEN" != "CHANGE_ME_GENERATE_WITH_OPENSSL_RAND_HEX_32" ]; then
    curl -s -H "X-QR-Token: ${QR_TOKEN}" https://guv-api.kivugreen.cd/api/whatsapp/qr | head -5
else
    echo "QR_TOKEN not configured - skipping authenticated test"
    curl -s https://guv-api.kivugreen.cd/api/whatsapp/qr | head -5
fi

# 4. Check API endpoints
echo -e "\n4. Testing API endpoints..."
curl -s https://guv-api.kivugreen.cd/api/trips/search?origin=Goma&destination=Bukavu&date=2026-12-08 | head -3

# 5. Check database
echo -e "\n5. Checking database..."
ssh ${SSH_HOST} << 'EOF'
    docker exec be-bus-booking-platform-db-1 psql -U postgres -d bus_booking -c "SELECT count(*) as users FROM users; SELECT count(*) as orgs FROM organizations; SELECT count(*) as journeys FROM journeys;"
EOF

# 6. Check WhatsApp session
echo -e "\n6. Checking WhatsApp session..."
ssh ${SSH_HOST} << 'EOF'
    ls -la /opt/guv/data/whatsapp/
EOF

# 7. Verify config files are in sync
echo -e "\n7. Verifying config sync..."
ssh ${SSH_HOST} << 'EOF'
    echo "--- /opt/guv/.env (source) ---"
    head -5 /opt/guv/.env
    echo ""
    echo "--- /opt/guv/bus-booking-platform/BE-bus-booking-platform/.env (used by docker) ---"
    head -5 /opt/guv/bus-booking-platform/BE-bus-booking-platform/.env
    echo ""
    echo "--- docker-compose.prod.yml ---"
    head -10 /opt/guv/bus-booking-platform/BE-bus-booking-platform/docker-compose.prod.yml
    echo ""
    echo "--- Caddyfile ---"
    head -10 /opt/guv/bus-booking-platform/BE-bus-booking-platform/Caddyfile
EOF

echo -e "\n${GREEN}Verification complete!${NC}"