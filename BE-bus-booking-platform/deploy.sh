#!/bin/bash
# ============================================
# GUV Bus Booking Platform - Production Deployment Script
# Server: guv-prod (95.216.18.142)
# Domains: guv.kivugreen.cd (frontend), guv.ai.kivugreen.cd (backend/API/WhatsApp)
# Config: /opt/guv/.env (source of truth, NEVER overwritten)
# ============================================

set -euo pipefail

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Configuration - Use SSH alias from ~/.ssh/config
SSH_HOST="guv-prod"
DEPLOY_DIR="/opt/guv"
REPO_DIR="${DEPLOY_DIR}/bus-booking-platform"
BE_DIR="${REPO_DIR}/BE-bus-booking-platform"

echo -e "${BLUE}============================================${NC}"
echo -e "${BLUE}  GUV Production Deployment${NC}"
echo -e "${BLUE}  Server: ${SSH_HOST} (${DEPLOY_DIR})${NC}"
echo -e "${BLUE}============================================${NC}"

# ============================================
# STEP 1: Verify prerequisites locally
# ============================================
echo -e "\n${YELLOW}[1/8] Verifying local build...${NC}"

cd "$(dirname "$0")"

# Verify Go backend builds
echo "Building Go backend..."
if ! go build ./...; then
    echo -e "${RED}❌ Go build failed${NC}"
    exit 1
fi
echo -e "${GREEN}✓ Go backend builds successfully${NC}"

# ============================================
# STEP 2: SSH to server and prepare directories
# ============================================
echo -e "\n${YELLOW}[2/8] Preparing server directories...${NC}"

ssh ${SSH_HOST} << 'EOF'
    set -euo pipefail

    # Create directory structure
    mkdir -p /opt/guv/data/postgres
    mkdir -p /opt/guv/data/whatsapp
    mkdir -p /opt/guv/backups
    mkdir -p /opt/guv/logs

    # Set permissions - Docker handles internal UIDs
    chmod 755 /opt/guv/data/postgres
    chmod 755 /opt/guv/data/whatsapp

    echo "✓ Server directories created"
EOF

# ============================================
# STEP 3: Sync deployment files FROM repo TO /opt/guv/
# ============================================
echo -e "\n${YELLOW}[3/8] Syncing deployment files to server...${NC}"

# Copy from local repo to server /opt/guv/ (NOT the other way around)
scp docker-compose.prod.yml Caddyfile .env.production.example \
    ${SSH_HOST}:${DEPLOY_DIR}/

echo -e "${GREEN}✓ Deployment files synced to ${DEPLOY_DIR}/${NC}"

# ============================================
# STEP 4: Setup .env on server (NEVER overwrite existing)
# ============================================
echo -e "\n${YELLOW}[4/8] Setting up environment...${NC}"

ssh ${SSH_HOST} << 'EOF'
    set -euo pipefail
    cd /opt/guv

    # Check if .env exists
    if [ ! -f .env ]; then
        cp .env.production.example .env
        echo -e "${YELLOW}⚠️  Created .env from template - YOU MUST EDIT IT WITH REAL VALUES${NC}"
        echo -e "${YELLOW}    Edit /opt/guv/.env with your production secrets${NC}"
    else
        echo "✓ .env already exists at /opt/guv/.env (preserved)"
    fi
EOF

# ============================================
# STEP 5: Pull latest code on server
# ============================================
echo -e "\n${YELLOW}[5/8] Pulling latest code on server...${NC}"

ssh ${SSH_HOST} << EOF
    set -euo pipefail
    cd ${DEPLOY_DIR}

    if [ -d "bus-booking-platform/.git" ]; then
        cd bus-booking-platform
        git fetch origin
        git checkout main
        git pull origin main
    else
        git clone -b main https://github.com/chrisayale/-bus-booking-platform.git bus-booking-platform
        cd bus-booking-platform
    fi

    echo "✓ Code updated at ${REPO_DIR}"
EOF

# ============================================
# STEP 6: Copy config FROM /opt/guv/ TO repo (for docker compose)
# ============================================
echo -e "\n${YELLOW}[6/8] Linking config files to project...${NC}"

ssh ${SSH_HOST} << 'EOF'
    set -euo pipefail
    cd /opt/guv/bus-booking-platform/BE-bus-booking-platform

    # Copy docker-compose.prod.yml and Caddyfile from /opt/guv/ to project
    # These are the runtime configs that docker compose reads
    cp /opt/guv/docker-compose.prod.yml .
    cp /opt/guv/Caddyfile .

    # CRITICAL: Use /opt/guv/.env as source of truth
    # This does NOT overwrite /opt/guv/.env - it copies TO the project for docker compose
    cp /opt/guv/.env .

    echo "✓ Config files linked (using /opt/guv/.env as source)"
EOF

# ============================================
# STEP 7: Build and start services
# ============================================
echo -e "\n${YELLOW}[7/8] Building and starting services...${NC}"

ssh ${SSH_HOST} << 'EOF'
    set -euo pipefail
    cd /opt/guv/bus-booking-platform/BE-bus-booking-platform

    # Pull base images
    docker compose -f docker-compose.prod.yml pull

    # Build services
    docker compose -f docker-compose.prod.yml build --no-cache

    # Start services
    docker compose -f docker-compose.prod.yml up -d

    echo "✓ Services started"
EOF

# ============================================
# STEP 8: Wait for services and verify
# ============================================
echo -e "\n${YELLOW}[8/8] Waiting for services to be healthy...${NC}"

sleep 15

ssh ${SSH_HOST} << 'EOF'
    set -euo pipefail
    cd /opt/guv/bus-booking-platform/BE-bus-booking-platform

    # Check service status
    docker compose -f docker-compose.prod.yml ps

    # Wait for Caddy to get certificates
    echo "Waiting for Caddy to provision certificates..."
    for i in {1..30}; do
        if docker compose -f docker-compose.prod.yml logs caddy 2>&1 | grep -q "certificate obtained successfully"; then
            echo "✓ Certificates obtained"
            break
        fi
        sleep 2
    done

    # Check API health
    echo "Checking API health..."
    for i in {1..20}; do
        if curl -sf http://localhost:8080/health > /dev/null 2>&1; then
            echo "✓ API is healthy"
            break
        fi
        sleep 2
    done
EOF

# ============================================
# STEP 9: Verify HTTPS endpoints
# ============================================
echo -e "\n${YELLOW}[9/9] Verifying HTTPS endpoints...${NC}"

# Test frontend
echo "Testing frontend (guv.kivugreen.cd)..."
if curl -sf -I https://guv.kivugreen.cd | grep -q "200 OK"; then
    echo -e "${GREEN}✓ Frontend accessible via HTTPS${NC}"
else
    echo -e "${RED}❌ Frontend not accessible${NC}"
fi

# Test backend API
echo "Testing backend API (guv.ai.kivugreen.cd)..."
if curl -sf -I https://guv.ai.kivugreen.cd/health | grep -q "200 OK"; then
    echo -e "${GREEN}✓ Backend API accessible via HTTPS${NC}"
else
    echo -e "${RED}❌ Backend API not accessible${NC}"
fi

# Test WhatsApp QR endpoint (requires QR_TOKEN)
echo "Testing WhatsApp QR endpoint..."
QR_TOKEN=$(ssh ${SSH_HOST} "grep '^QR_TOKEN=' /opt/guv/.env | cut -d'=' -f2-")
if [ -n "$QR_TOKEN" ] && [ "$QR_TOKEN" != "CHANGE_ME_GENERATE_WITH_OPENSSL_RAND_HEX_32" ]; then
    if curl -sf -H "X-QR-Token: ${QR_TOKEN}" https://guv.ai.kivugreen.cd/api/whatsapp/qr | grep -q "qr_code"; then
        echo -e "${GREEN}✓ WhatsApp QR endpoint working (with token)${NC}"
    else
        echo -e "${YELLOW}⚠️  WhatsApp QR endpoint returned unexpected response${NC}"
    fi
else
    echo -e "${YELLOW}⚠️  QR_TOKEN not configured in /opt/guv/.env - skipping QR test${NC}"
fi

echo -e "\n${BLUE}============================================${NC}"
echo -e "${GREEN}  Deployment Complete!${NC}"
echo -e "${BLUE}============================================${NC}"
echo -e "\n${YELLOW}Config location:${NC} /opt/guv/.env (source of truth)"
echo -e "${YELLOW}Project location:${NC} /opt/guv/bus-booking-platform"
echo -e "\n${YELLOW}Next steps if first deploy:${NC}"
echo "1. Edit /opt/guv/.env on the server with real production values"
echo "2. Ensure DNS A records point to 95.216.18.142:"
echo "   - guv.kivugreen.cd → 95.216.18.142"
echo "   - guv.ai.kivugreen.cd → 95.216.18.142"
echo "3. Check logs: ssh guv-prod 'cd /opt/guv/bus-booking-platform/BE-bus-booking-platform && docker compose -f docker-compose.prod.yml logs -f'"
echo "4. Monitor Caddy certificates: docker compose -f docker-compose.prod.yml logs caddy"
echo ""
echo -e "${GREEN}Frontend:${NC} https://guv.kivugreen.cd"
echo -e "${GREEN}Backend API:${NC} https://guv.ai.kivugreen.cd"
echo -e "${GREEN}WhatsApp QR:${NC} https://guv.ai.kivugreen.cd/api/whatsapp/qr (requires X-QR-Token)"