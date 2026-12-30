#!/bin/bash
# ============================================
# GUV Production Backup & Restore Script
# ============================================
# The restore never deletes anything: the current database and WhatsApp session are
# renamed and kept on the server.

set -euo pipefail

SERVER="root@95.216.18.142"
BACKUP_DIR="/opt/guv/backups"
DATE=$(date +%Y%m%d_%H%M%S)
DB_CONTAINER="${DB_CONTAINER:-}" # set it if the database container is not found

GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
NC='\033[0m'

usage() {
    echo "Usage: $0 {backup|restore} [backup_file]"
    echo "  backup              - Create full backup"
    echo "  restore <file>      - Restore from backup file (manifest_<date>.txt)"
    exit 1
}

# Runs the script given on stdin on the server, after these shared settings.
# Arguments must not contain spaces.
remote() {
    { cat << 'EOS'
set -euo pipefail
umask 077 # backups hold secrets and customer data
GUV_DIR="/opt/guv"
BACKUP_DIR="$GUV_DIR/backups"
PROJECT_DIR="$GUV_DIR/bus-booking-platform/BE-bus-booking-platform"
DB_NAME="bus_booking"

find_database() { # find_database [container]
    DB=${1:-$(docker ps --filter label=com.docker.compose.service=db --format '{{.Names}}')}
    if [ -z "$DB" ] || [ "$(wc -l <<< "$DB")" -ne 1 ]; then
        echo "Database container not found, or several found. Run again with DB_CONTAINER=<name>:"
        docker ps --format '  {{.Names}} ({{.Image}})'
        exit 1
    fi
}
EOS
    cat; } | tr -d '\r' | ssh "$SERVER" bash -s -- "$@"
}

backup() {
    echo -e "${YELLOW}Creating backup...${NC}"

    remote "$DATE" "$DB_CONTAINER" << 'EOF_REMOTE' || { echo -e "${RED}Backup failed${NC}"; exit 1; }
main() {
    local date="$1"
    find_database "${2:-}"
    mkdir -p "$BACKUP_DIR"

    # The final name is only given to a complete backup
    echo "Backing up database..."
    local file="$BACKUP_DIR/db_$date.sql.gz"
    docker exec "$DB" pg_dump -U postgres "$DB_NAME" < /dev/null | gzip > "$file.partial"
    gunzip -c "$file.partial" | tail -n 20 | grep -q 'PostgreSQL database dump complete'
    mv "$file.partial" "$file"

    # tar returns 1 when WhatsApp writes to a file during the copy
    echo "Backing up WhatsApp session..."
    local code=0
    tar -czf "$BACKUP_DIR/whatsapp_$date.tar.gz" -C "$GUV_DIR/data/whatsapp" . || code=$?
    [ "$code" -le 1 ]

    cp "$GUV_DIR/.env" "$BACKUP_DIR/env_$date.bak"

    cat > "$BACKUP_DIR/manifest_$date.txt" << MANIFEST
Backup Date: $date
Database: db_$date.sql.gz
WhatsApp: whatsapp_$date.tar.gz
Env: env_$date.bak
MANIFEST
    ls -lh "$BACKUP_DIR"/*_"$date"*
}
main "$@"
EOF_REMOTE
    echo -e "${GREEN}✓ Backup created: ${BACKUP_DIR}/manifest_${DATE}.txt${NC}"
}

restore() {
    local date_str
    date_str=$(basename "$1" | sed -n 's/.*_\([0-9]\{8\}_[0-9]\{6\}\)\..*/\1/p')
    if [ -z "$date_str" ]; then
        echo -e "${RED}Error: expected a file such as manifest_20261208_120000.txt${NC}"
        usage
    fi

    echo -e "${YELLOW}Restoring from backup ${date_str}...${NC}"
    echo -e "${RED}⚠️  THE SITE WILL GO BACK TO THIS DATE: later bookings and payments will no longer appear!${NC}"
    read -r -p "Type 'RESTORE' to confirm: " confirm
    if [ "$confirm" != "RESTORE" ]; then
        echo "Aborted."
        exit 1
    fi

    # An old .env may hold a password the database no longer accepts
    echo "The current .env is kept unless you ask otherwise."
    read -r -p "Type 'ENV' to also restore the old .env, or press Enter to keep the current one: " env_choice
    [ "$env_choice" = "ENV" ] || env_choice="KEEP"

    # Pre-restore safety backup
    echo -e "${YELLOW}Creating safety backup before restore...${NC}"
    backup

    remote "$date_str" "$DATE" "$env_choice" "$DB_CONTAINER" << 'EOF_REMOTE' || { echo -e "${RED}Restore failed: read the messages above${NC}"; exit 1; }
main() {
    local from="$1" now="$2" env_choice="$3"
    local new_db="${DB_NAME}_restore_$now" old_db="${DB_NAME}_before_$now"
    local old_whatsapp="$GUV_DIR/data/whatsapp_before_$now"
    find_database "${4:-}"

    local file
    for file in "db_$from.sql.gz" "whatsapp_$from.tar.gz" "env_$from.bak"; do
        if [ ! -s "$BACKUP_DIR/$file" ]; then
            echo "Missing or empty backup file: $BACKUP_DIR/$file. Nothing was changed."
            exit 1
        fi
    done
    gzip -t "$BACKUP_DIR/whatsapp_$from.tar.gz"

    # Load the backup next to the live database. Any error stops here, with the site
    # still running on its current data.
    echo "Loading the backup into $new_db..."
    docker exec "$DB" createdb -U postgres -T template0 "$new_db" < /dev/null
    gunzip -c "$BACKUP_DIR/db_$from.sql.gz" |
        docker exec -i "$DB" psql -X -q -v ON_ERROR_STOP=1 --single-transaction -U postgres -d "$new_db" > /dev/null || {
        docker exec "$DB" dropdb -U postgres "$new_db" < /dev/null # still empty
        echo "This backup cannot be loaded. The site was not changed."
        exit 1
    }
    echo "Restored: $(docker exec "$DB" psql -X -At -U postgres -d "$new_db" -c \
        "SELECT (SELECT COUNT(*) FROM users) || ' users, ' || (SELECT COUNT(*) FROM bookings) || ' bookings, ' || (SELECT COUNT(*) FROM tickets) || ' tickets'" < /dev/null)"

    # From here the site is stopped; it is started again even if a step fails
    cd "$PROJECT_DIR"
    trap 'docker compose -f docker-compose.prod.yml up -d --no-build --no-deps api frontend < /dev/null' EXIT
    docker compose -f docker-compose.prod.yml stop api frontend < /dev/null

    echo "Restoring WhatsApp session (the current one is kept in $old_whatsapp)..."
    mkdir "$old_whatsapp"
    find "$GUV_DIR/data/whatsapp" -mindepth 1 -maxdepth 1 -exec mv {} "$old_whatsapp/" \;
    tar -xzf "$BACKUP_DIR/whatsapp_$from.tar.gz" -C "$GUV_DIR/data/whatsapp"

    if [ "$env_choice" = "ENV" ]; then
        echo "Restoring .env..."
        cp "$BACKUP_DIR/env_$from.bak" "$GUV_DIR/.env"
        cp "$GUV_DIR/.env" "$PROJECT_DIR/.env"
    fi

    # Last step, both names change together or not at all
    echo "Switching to the restored database..."
    docker exec -i "$DB" psql -X -q -v ON_ERROR_STOP=1 -U postgres -d postgres << SQL
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$DB_NAME' \g /dev/null
BEGIN;
ALTER DATABASE $DB_NAME RENAME TO $old_db;
ALTER DATABASE $new_db RENAME TO $DB_NAME;
COMMIT;
SQL

    echo "The previous data is kept in database $old_db."
}
main "$@"
EOF_REMOTE
    echo -e "${GREEN}✓ Restore complete${NC}"
    echo "The version of the site is unchanged. The API applies any missing migration when it starts."
}

case "${1:-}" in
    backup)
        backup
        ;;
    restore)
        [ -n "${2:-}" ] || usage
        restore "$2"
        ;;
    *)
        usage
        ;;
esac
