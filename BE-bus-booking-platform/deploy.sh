#!/bin/bash
# ============================================
# GUV - Mise en ligne sur guv-prod
# ============================================
# À lancer depuis votre ordinateur, dans Git Bash :  ./deploy.sh
#
# Met en ligne la branche main de GitHub :
#   1. sauvegarde et contrôles (pre-deploy-check.sh) ;
#   2. construction de la nouvelle version, pendant que l'ancienne tourne ;
#   3. répétition : démarrage sur une copie de la base, sans accès à Internet ;
#   4. remplacement de l'API et du site, puis vérification.
#
# Le serveur héberge d'autres sites, servis par le même Caddy. Le script ne modifie
# jamais le Caddyfile du serveur ni /opt/guv/.env, et ne redémarre ni Caddy ni la base.
#
# Résultat : 0 = en ligne et vérifié, 1 = échec (lire le message ❌).

set -euo pipefail
cd "$(dirname "$0")"

SSH_HOST="guv-prod"

echo "== Vérification du code local"
go build ./...

echo
echo "== Sauvegarde et contrôles sur $SSH_HOST"
tr -d '\r' < pre-deploy-check.sh | ssh "$SSH_HOST" DB_CONTAINER=be-bus-booking-platform-db-1 bash -s

tr -d '\r' << 'EOF_REMOTE' | ssh -o ServerAliveInterval=30 "$SSH_HOST" bash -s
set -euo pipefail

GUV_DIR="/opt/guv"
BACKUP_DIR="$GUV_DIR/backups"
PROJECT_DIR="$GUV_DIR/bus-booking-platform/BE-bus-booking-platform"
PROJECT="be-bus-booking-platform"
DB="$PROJECT-db-1"
API="$PROJECT-api-1"
CADDY="$PROJECT-caddy-1"
REHEARSAL="guv-repetition"
DATE=$(date +%Y%m%d_%H%M%S)
# Cette version et les précédentes effacent des agences à chaque démarrage
LAST_UNSAFE="d5b8475353a3424a5c12700dea40e01204258e06"
SWITCHED=""
EXPLAINED=""

fail() {
    EXPLAINED=1
    echo "❌ $*"
    if [ -n "$SWITCHED" ]; then
        echo "   La bascule a commencé : le site est peut-être en panne."
        echo "   Journal de l'API : ssh guv-prod docker logs --tail 50 $API"
        echo "   Base d'avant la bascule : $BACKUP_DIR/db_$DATE.sql.gz"
        echo "   Ne relancez pas l'ancienne API (image :avant-$DATE) sans vérifier : la version"
        echo "   ${LAST_UNSAFE:0:7} et les précédentes effacent des agences à chaque démarrage."
    else
        echo "   L'ancienne version tourne toujours, rien n'a été mis en ligne."
    fi
    exit 1
}

compose() { docker compose -f docker-compose.prod.yml "$@"; }

env_value() { sed -n "s/^$1=//p" "$GUV_DIR/.env" | tail -n 1; }

started() { docker inspect -f '{{.State.StartedAt}}' "$DB" "$CADDY"; }

# count_rows <conteneur> : une ligne « table nombre » par table importante
count_rows() {
    local t sql=""
    for t in organizations pending_agencies users buses routes journeys bookings tickets payments whatsmeow_device; do
        sql+="${sql:+ UNION ALL }SELECT '$t', COUNT(*) FROM $t"
    done
    docker exec "$1" psql -X -At -F ' ' -v ON_ERROR_STOP=1 -U postgres -d bus_booking -c "$sql"
}

# lost_rows <avant> <après> : les tables qui ont perdu des lignes
lost_rows() {
    awk 'NR == FNR { before[$1] = $2; next } $2 < before[$1] { print "   " $1 " : " before[$1] " -> " $2 }' \
        <(echo "$1") <(echo "$2")
}

# sites : code de réponse de chaque site servi par Caddy, dont ceux des autres projets
sites() {
    local address host port
    awk '/^[^ \t#({}].*\{[ \t\r]*$/ { sub(/\{[ \t\r]*$/, ""); gsub(/[, \t]+/, "\n"); print }' Caddyfile \
        | grep . | while read -r address; do
        host=${address#*://}
        case "$address" in http://*) port=80 ;; *) port=443; address="https://$host" ;; esac
        echo "$address $(curl -sk -o /dev/null -m 10 -w '%{http_code}' --resolve "$host:$port:127.0.0.1" "$address/" || true)"
    done
}

clean_rehearsal() {
    docker rm -fv "$REHEARSAL-api" "$REHEARSAL-db" > /dev/null 2>&1 || true
    docker network rm "$REHEARSAL" > /dev/null 2>&1 || true
}

# Une commande qui échoue sans message ne doit pas passer inaperçue
on_exit() {
    local code=$?
    clean_rehearsal
    [ "$code" -eq 0 ] || [ -n "$EXPLAINED" ] || fail "Arrêt inattendu : lisez l'erreur ci-dessus."
}

check_settings() {
    local name
    [ -f "$GUV_DIR/.env" ] || fail "$GUV_DIR/.env n'existe pas."
    for name in POSTGRES_PASSWORD JWT_SECRET QR_TOKEN; do
        [ -n "$(env_value $name)" ] || fail "$name est vide dans $GUV_DIR/.env."
    done
    if grep -rqF -- "$(env_value JWT_SECRET)" .env.example .env.production.example docker-compose.yml; then
        fail "JWT_SECRET est une valeur publiée dans le dépôt : n'importe qui peut devenir administrateur."
    fi
}

update_code() {
    local other
    git fetch -q origin main || fail "GitHub ne répond pas."
    [ "$(git symbolic-ref --short HEAD)" = main ] || fail "Le serveur n'est pas sur la branche main."
    if git merge-base --is-ancestor origin/main "$LAST_UNSAFE"; then
        fail "La branche main contient encore l'ancienne version : fusionnez d'abord la PR."
    fi
    other=$(git diff --name-only HEAD -- . ../FE-bus-booking-platform \
        ':!Caddyfile' ':!docker-compose.prod.yml')
    [ -z "$other" ] || fail "Fichiers modifiés directement sur le serveur : $other"
    git diff --quiet HEAD origin/main -- Caddyfile \
        || fail "Le Caddyfile a changé dans le dépôt. Reportez ce changement à la main : celui du serveur contient d'autres sites."

    # Le fichier compose du serveur a perdu ses réglages : celui du dépôt le remplace
    git checkout -q -- docker-compose.prod.yml
    git merge -q --ff-only origin/main || fail "Le code du serveur ne peut pas être mis à jour."
    cp "$GUV_DIR/.env" .env
    echo "Version : $(git log -1 --format='%h %s')"
}

backup() {
    (
        umask 077 # données de clients et secrets
        cp Caddyfile "$BACKUP_DIR/Caddyfile_$DATE.bak" &&
            cp docker-compose.prod.yml "$BACKUP_DIR/compose_$DATE.bak" &&
            cp .env "$BACKUP_DIR/env_projet_$DATE.bak"
    ) || fail "La sauvegarde des réglages a échoué."
}

rehearse() {
    local before after lost
    clean_rehearsal
    (
        umask 077
        docker exec "$DB" pg_dump -U postgres bus_booking | gzip > "$BACKUP_DIR/db_$DATE.sql.gz.partiel" &&
            mv "$BACKUP_DIR/db_$DATE.sql.gz.partiel" "$BACKUP_DIR/db_$DATE.sql.gz"
    ) || fail "La sauvegarde de la base a échoué."

    # Réseau fermé : la copie ne peut joindre ni WhatsApp, ni FlexPay, ni la vraie base
    docker network create --internal "$REHEARSAL" > /dev/null
    docker run -d --name "$REHEARSAL-db" --network "$REHEARSAL" -e POSTGRES_HOST_AUTH_METHOD=trust \
        -e POSTGRES_DB=bus_booking postgres:16-alpine > /dev/null
    wait_for 30 docker exec "$REHEARSAL-db" pg_isready -q -h 127.0.0.1 -U postgres \
        || fail "La base de répétition ne démarre pas."
    gunzip -c "$BACKUP_DIR/db_$DATE.sql.gz" | docker exec -i "$REHEARSAL-db" \
        psql -X -q -v ON_ERROR_STOP=1 -U postgres -d bus_booking > /dev/null \
        || fail "La sauvegarde de la base ne se restaure pas."
    before=$(count_rows "$REHEARSAL-db")

    docker run -d --name "$REHEARSAL-api" --network "$REHEARSAL" --env-file "$GUV_DIR/.env" \
        -e PORT=8080 -e ENVIRONMENT=production -e WHATSAPP_STORE_PATH=/tmp/whatsapp \
        -e DATABASE_URL="postgres://postgres@$REHEARSAL-db:5432/bus_booking?sslmode=disable" \
        "$PROJECT-api" > /dev/null
    if ! wait_for 60 docker exec "$REHEARSAL-api" wget -q --spider http://127.0.0.1:8080/api/health; then
        docker logs --tail 30 "$REHEARSAL-api" 2>&1 || true
        fail "La nouvelle version ne démarre pas sur une copie de vos données."
    fi
    after=$(count_rows "$REHEARSAL-db")
    lost=$(lost_rows "$before" "$after")
    [ -z "$lost" ] || fail "La nouvelle version efface des données au démarrage :
$lost"
    clean_rehearsal
    echo "✅ La nouvelle version démarre sur une copie de vos données, sans rien perdre"
}

# wait_for <secondes> <commande...>
wait_for() {
    local end=$((SECONDS + $1))
    shift
    until "$@" > /dev/null 2>&1; do
        [ "$SECONDS" -lt "$end" ] || return 1
        sleep 1
    done
}

switch() {
    local service
    for service in api frontend; do
        docker tag "$(docker inspect -f '{{.Image}}' "$PROJECT-$service-1")" "$PROJECT-$service:avant-$DATE"
    done
    SWITCHED=1
    for service in api frontend; do
        compose up -d --no-build --no-deps --wait --wait-timeout 180 "$service" \
            || fail "Le service $service ne répond pas."
    done
}

same_sites() { [ "$(sites)" = "$SITES_BEFORE" ]; }

main() {
    exec 9> "$GUV_DIR/.deploy.lock"
    flock -n 9 || fail "Une autre mise en ligne est en cours."
    cd "$PROJECT_DIR"
    trap on_exit EXIT

    local containers rows rows_after lost caddyfile
    containers=$(started)
    caddyfile=$(sha256sum Caddyfile)
    SITES_BEFORE=$(sites)

    echo
    echo "== Code et réglages"
    check_settings
    backup
    update_code

    echo
    echo "== Construction (l'ancienne version tourne toujours)"
    compose build api frontend || fail "La construction a échoué."

    echo
    echo "== Répétition"
    rehearse

    echo
    echo "== Mise en ligne"
    rows=$(count_rows "$DB")
    switch

    echo
    echo "== Vérification"
    rows_after=$(count_rows "$DB") || fail "Impossible de compter les données après la mise en ligne."
    lost=$(lost_rows "$rows" "$rows_after")
    [ -z "$lost" ] || fail "Des données ont disparu pendant la mise en ligne :
$lost"
    echo "✅ Aucune donnée perdue"
    [ "$(started)" = "$containers" ] && [ "$(sha256sum Caddyfile)" = "$caddyfile" ] \
        || fail "Caddy, son réglage ou la base ont changé pendant la mise en ligne."
    echo "✅ Caddy et la base n'ont pas été touchés"
    wait_for 30 same_sites || fail "Des sites ne répondent plus comme avant (< avant, > après) :
$(diff <(echo "$SITES_BEFORE") <(sites) || true)"
    echo "✅ Tous les sites répondent comme avant :"
    echo "$SITES_BEFORE" | sed 's/^/   /'
    curl -skf -o /dev/null -m 10 --resolve guv-api.kivugreen.cd:443:127.0.0.1 https://guv-api.kivugreen.cd/api/health \
        || fail "L'API ne répond pas à travers Caddy."
    echo
    echo "✅ Mise en ligne terminée : $(git log -1 --format=%h)"
    echo "   Vérifiez WhatsApp en envoyant un message au bot."
}

main < /dev/null
EOF_REMOTE
