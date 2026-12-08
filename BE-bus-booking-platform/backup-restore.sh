#!/bin/bash
# ============================================
# GUV Production Backup & Restore Script
# ============================================

set -euo pipefail

SERVER_IP="95.216.18.142"
SERVER_USER="root"
BACKUP_DIR="/opt/guv/backups"
DATE=$(date +%Y%m%d_%H%M%S)

GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
NC='\033[0m'

usage() {
    echo "Usage: $0 {backup|restore} [backup_file]"
    echo "  backup              - Create full backup"
    echo "  restore <file>      - Restore from backup file"
    exit 1
}

backup() {
    echo -e "${YELLOW}Creating backup...${NC}"

    ssh ${SERVER_USER}@${SERVER_IP} << EOF
        set -euo pipefail
        mkdir -p ${BACKUP_DIR}

        # Backup PostgreSQL
        echo "Backing up database..."
        docker exec guv-db-1 pg_dump -U postgres bus_booking | gzip > ${BACKUP_DIR}/db_${DATE}.sql.gz

        # Backup WhatsApp session
        echo "Backing up WhatsApp session..."
        tar -czf ${BACKUP_DIR}/whatsapp_${DATE}.tar.gz -C /opt/guv/data/whatsapp .

        # Backup .env
        cp /opt/guv/bus-booking-platform/BE-bus-booking-platform/.env ${BACKUP_DIR}/env_${DATE}.bak

        # Create manifest
        cat > ${BACKUP_DIR}/manifest_${DATE}.txt << MANIFEST
Backup Date: ${DATE}
Database: db_${DATE}.sql.gz
WhatsApp: whatsapp_${DATE}.tar.gz
Env: env_${DATE}.bak
MANIFEST

        echo -e "${GREEN}✓ Backup created: ${BACKUP_DIR}/manifest_${DATE}.txt${NC}"
        ls -lh ${BACKUP_DIR}/*_${DATE}*
EOF
}

restore() {
    local backup_file="$1"
    if [ -z "$backup_file" ]; then
        echo -e "${RED}Error: Backup file required${NC}"
        usage
    fi

    # Extract date from backup file
    local date_str=$(basename "$backup_file" | sed 's/.*_\([0-9]\{8\}_[0-9]\{6\}\).*/\1/')

    echo -e "${YELLOW}Restoring from backup ${date_str}...${NC}"
    echo -e "${RED}⚠️  THIS WILL OVERWRITE CURRENT DATA!${NC}"
    read -p "Type 'RESTORE' to confirm: " confirm
    if [ "$confirm" != "RESTORE" ]; then
        echo "Aborted."
        exit 1
    fi

    # Pre-restore safety backup
    echo -e "${YELLOW}Creating safety backup before restore...${NC}"
    backup

    ssh ${SERVER_USER}@${SERVER_IP} << EOF
        set -euo pipefail

        # Stop services
        cd /opt/guv/bus-booking-platform/BE-bus-booking-platform
        docker compose -f docker-compose.prod.yml stop api frontend

        # Restore database
        echo "Restoring database..."
        gunzip -c ${BACKUP_DIR}/db_${date_str}.sql.gz | docker exec -i guv-db-1 psql -U postgres -d bus_booking

        # Restore WhatsApp session
        echo "Restoring WhatsApp session..."
        rm -rf /opt/guv/data/whatsapp/*
        tar -xzf ${BACKUP_DIR}/whatsapp_${date_str}.tar.gz -C /opt/guv/data/whatsapp

        # Restore .env (with confirmation)
        echo -e "${YELLOW}Restoring .env from backup...${NC}"
        cp ${BACKUP_DIR}/env_${date_str}.bak /opt/guv/bus-booking-platform/BE-bus-booking-platform/.env

        # Restart services
        docker compose -f docker-compose.prod.yml start api frontend

        echo -e "${GREEN}✓ Restore complete${NC}"
EOF
}

case "${1:-}" in
    backup)
        backup
        ;;
    restore)
        restore "${2:-}"
        ;;
    *)
        usage
        ;;
esac