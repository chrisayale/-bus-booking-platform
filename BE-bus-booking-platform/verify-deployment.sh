#!/bin/bash
# ============================================
# GUV Production Deployment Verification Script
# ============================================

set -euo pipefail

SERVER_IP="95.216.18.142"
SERVER_USER="root"

GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
NC='\033[0m'

echo -e "${YELLOW}Verifying GUV deployment on ${SERVER_IP}...${NC}\n"

# 1. Check Docker services
echo "1. Checking Docker services..."
ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
    cd /opt/guv/bus-booking-platform/BE-bus-booking-platform
    docker compose -f docker-compose.prod.yml ps --format "table {{.Name}}\t{{.Status}}\t{{.Ports}}"
EOF

# 2. Check Caddy certificates
echo -e "\n2. Checking Caddy certificates..."
ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
    docker logs guv-caddy-1 2>&1 | tail -20
EOF

# 3. Test HTTPS endpoints
echo -e "\n3. Testing HTTPS endpoints..."

echo "Frontend (guv.kivugreen.cd):"
curl -sI https://guv.kivugreen.cd | head -1

echo "Backend Health (guv.ai.kivugreen.cd/health):"
curl -sI https://guv.ai.kivugreen.cd/health | head -1

echo "WhatsApp QR (guv.ai.kivugreen.cd/api/whatsapp/qr):"
curl -s https://guv.ai.kivugreen.cd/api/whatsapp/qr | head -5

# 4. Check API endpoints
echo -e "\n4. Testing API endpoints..."
curl -s https://guv.ai.kivugreen.cd/api/trips/search?origin=Goma&destination=Bukavu&date=2026-12-08 | head -3

# 5. Check database
echo -e "\n5. Checking database..."
ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
    docker exec guv-db-1 psql -U postgres -d bus_booking -c "SELECT count(*) as users FROM users; SELECT count(*) as orgs FROM organizations; SELECT count(*) as journeys FROM journeys;"
EOF

# 6. Check WhatsApp session
echo -e "\n6. Checking WhatsApp session..."
ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
    ls -la /opt/guv/data/whatsapp/
EOF

echo -e "\n${GREEN}Verification complete!${NC}"