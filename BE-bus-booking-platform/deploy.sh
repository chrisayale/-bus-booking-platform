#!/bin/bash
# ============================================
# GUV Bus Booking Platform - Production Deployment Script
# Server: 95.216.18.142
# Domains: guv.kivugreen.cd (frontend), guv.ai.kivugreen.cd (backend/API/WhatsApp)
# ============================================

set -euo pipefail

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Configuration
SERVER_IP="95.216.18.142"
SERVER_USER="root"
DEPLOY_DIR="/opt/guv"
REPO_URL="https://github.com/chrisayale/-bus-booking-platform.git"
BRANCH="main"

echo -e "${BLUE}============================================${NC}"
echo -e "${BLUE}  GUV Production Deployment${NC}"
echo -e "${BLUE}  Server: ${SERVER_IP}${NC}"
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
# STEP 2: SSH to server and prepare
# ============================================
echo -e "\n${YELLOW}[2/8] Preparing server directories...${NC}"

ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
    set -euo pipefail

    # Create directory structure
    mkdir -p /opt/guv/data/postgres
    mkdir -p /opt/guv/data/whatsapp
    mkdir -p /opt/guv/backups
    mkdir -p /opt/guv/logs

    # Set ownership for PostgreSQL (UID 999) and WhatsApp (UID 1000/root)
    # Docker will handle permissions inside containers, but set base dirs readable
    chmod 755 /opt/guv/data/postgres
    chmod 755 /opt/guv/data/whatsapp

    echo "✓ Server directories created"
EOF

# ============================================
# STEP 3: Copy deployment files to server
# ============================================
echo -e "\n${YELLOW}[3/8] Copying deployment files to server...${NC}"

scp docker-compose.prod.yml Caddyfile .env.production.example \
    ${SERVER_USER}@${SERVER_IP}:${DEPLOY_DIR}/

echo -e "${GREEN}✓ Files copied${NC}"

# ============================================
# STEP 4: Setup .env on server
# ============================================
echo -e "\n${YELLOW}[4/8] Setting up environment...${NC}"

ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
    set -euo pipefail
    cd /opt/guv

    # Check if .env exists
    if [ ! -f .env ]; then
        cp .env.production.example .env
        echo -e "${YELLOW}⚠️  Created .env from template - YOU MUST EDIT IT WITH REAL VALUES${NC}"
        echo -e "${YELLOW}    Edit /opt/guv/.env with your production secrets${NC}"
    else
        echo "✓ .env already exists"
    fi
EOF

# ============================================
# STEP 5: Pull latest code on server
# ============================================
echo -e "\n${YELLOW}[5/8] Pulling latest code on server...${NC}"

ssh ${SERVER_USER}@${SERVER_IP} << EOF
    set -euo pipefail
    cd /opt/guv

    if [ -d "bus-booking-platform/.git" ]; then
        cd bus-booking-platform
        git fetch origin
        git checkout ${BRANCH}
        git pull origin ${BRANCH}
    else
        git clone -b ${BRANCH} ${REPO_URL} bus-booking-platform
        cd bus-booking-platform
    fi

    # Copy docker-compose and Caddyfile to project root
    cp /opt/guv/docker-compose.prod.yml /opt/guv/bus-booking-platform/BE-bus-booking-platform/
    cp /opt/guv/Caddyfile /opt/guv/bus-booking-platform/BE-bus-booking-platform/
    cp /opt/guv/.env /opt/guv/bus-booking-platform/BE-bus-booking-platform/

    echo "✓ Code updated"
EOF

# ============================================
# STEP 6: Build and start services
# ============================================
echo -e "\n${YELLOW}[6/8] Building and starting services...${NC}"

ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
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
# STEP 7: Wait for services and verify
# ============================================
echo -e "\n${YELLOW}[7/8] Waiting for services to be healthy...${NC}"

sleep 15

ssh ${SERVER_USER}@${SERVER_IP} << 'EOF'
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
# STEP 8: Verify HTTPS endpoints
# ============================================
echo -e "\n${YELLOW}[8/8] Verifying HTTPS endpoints...${NC}"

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

# Test WhatsApp QR endpoint
echo "Testing WhatsApp QR endpoint..."
if curl -sf https://guv.ai.kivugreen.cd/api/whatsapp/qr | grep -q "qr_code"; then
    echo -e "${GREEN}✓ WhatsApp QR endpoint working${NC}"
else
    echo -e "${YELLOW}⚠️  WhatsApp QR endpoint may need WhatsApp connection${NC}"
fi

echo -e "\n${BLUE}============================================${NC}"
echo -e "${GREEN}  Deployment Complete!${NC}"
echo -e "${BLUE}============================================${NC}"
echo -e "\n${YELLOW}Next steps:${NC}"
echo "1. Edit /opt/guv/.env on the server with real production values"
echo "2. Ensure DNS A records point to ${SERVER_IP}:"
echo "   - guv.kivugreen.cd → ${SERVER_IP}"
echo "   - guv.ai.kivugreen.cd → ${SERVER_IP}"
echo "3. Check logs: ssh ${SERVER_USER}@${SERVER_IP} 'cd /opt/guv/bus-booking-platform/BE-bus-booking-platform && docker compose -f docker-compose.prod.yml logs -f'"
echo "4. Monitor Caddy certificates: docker compose -f docker-compose.prod.yml logs caddy"
echo ""
echo -e "${GREEN}Frontend:${NC} https://guv.kivugreen.cd"
echo -e "${GREEN}Backend API:${NC} https://guv.ai.kivugreen.cd"
echo -e "${GREEN}WhatsApp QR:${NC} https://guv.ai.kivugreen.cd/api/whatsapp/qr"