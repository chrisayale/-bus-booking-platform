#!/bin/bash
# ============================================
# GUV - Sauvegarde et contrôles avant déploiement
# ============================================
# À lancer depuis votre ordinateur, dans Git Bash :
#
#   tr -d '\r' < pre-deploy-check.sh | ssh guv-prod bash -s
#
# 1. Sauvegarde la base, la session WhatsApp et le .env dans /opt/guv/backups.
# 2. Cherche ce qui empêcherait la nouvelle version de démarrer.
# 3. Liste les paiements encaissés qui semblent ne pas avoir de billet.
#
# La base est seulement lue : PostgreSQL refuse toute écriture pendant les contrôles.
# Le script n'arrête aucun service.
#
# Résultat : 0 = vous pouvez déployer, 1 = échec ou problème à corriger avant.

set -euo pipefail
umask 077 # la sauvegarde et le rapport contiennent des secrets et des données de clients

GUV_DIR="${GUV_DIR:-/opt/guv}"
BACKUP_DIR="$GUV_DIR/backups"
DB_NAME="bus_booking"
DATE=$(date +%Y%m%d_%H%M%S)

fail() {
    echo "❌ $*"
    exit 1
}

find_database() {
    if [ -z "${DB_CONTAINER:-}" ]; then
        DB_CONTAINER=$(docker ps --filter label=com.docker.compose.service=db --format '{{.Names}}')
    fi
    if [ -z "$DB_CONTAINER" ] || [ "$(wc -l <<< "$DB_CONTAINER")" -ne 1 ]; then
        docker ps --format '  {{.Names}} ({{.Image}})'
        fail "Conteneur de la base introuvable ou ambigu. Relancez avec : ssh guv-prod DB_CONTAINER=<nom> bash -s"
    fi
    echo "Base : $DB_NAME, conteneur $DB_CONTAINER"
}

# query <options psql> <requête>
query() {
    docker exec -e PGOPTIONS='-c default_transaction_read_only=on' "$DB_CONTAINER" \
        psql -X -q -v ON_ERROR_STOP=1 -U postgres -d "$DB_NAME" "$1" -c "$2" < /dev/null
}

backup() {
    echo
    echo "== 1. Sauvegarde"
    local db="$BACKUP_DIR/db_$DATE.sql.gz"

    # Le nom définitif n'est donné qu'à une sauvegarde complète
    docker exec "$DB_CONTAINER" pg_dump -U postgres "$DB_NAME" < /dev/null | gzip > "$db.partiel" \
        || fail "La sauvegarde de la base a échoué. Ne déployez pas."
    gzip -t "$db.partiel" || fail "Le fichier de sauvegarde est abîmé. Ne déployez pas."
    [ "$(gunzip -c "$db.partiel" | grep -cE '^CREATE TABLE public\.(users|bookings|tickets|payments) |^-- PostgreSQL database dump complete')" -eq 5 ] \
        || fail "La sauvegarde est incomplète. Ne déployez pas."
    mv "$db.partiel" "$db"

    # tar renvoie 1 quand WhatsApp écrit dans un fichier pendant la copie
    local code=0
    tar -czf "$BACKUP_DIR/whatsapp_$DATE.tar.gz" -C "$GUV_DIR/data/whatsapp" . || code=$?
    [ "$code" -le 1 ] || fail "La sauvegarde de la session WhatsApp a échoué."
    [ "$code" -eq 0 ] || echo "⚠️  WhatsApp écrivait pendant la copie : au pire, il faudra rescanner le QR code."

    cp "$GUV_DIR/.env" "$BACKUP_DIR/env_$DATE.bak" || fail "La sauvegarde du .env a échoué."

    cat > "$BACKUP_DIR/manifest_$DATE.txt" << MANIFEST
Backup Date: $DATE
Database: db_$DATE.sql.gz
WhatsApp: whatsapp_$DATE.tar.gz
Env: env_$DATE.bak
MANIFEST
    echo "✅ Sauvegarde complète :"
    ls -lh "$BACKUP_DIR"/*_"$DATE"*
}

BLOCKERS=0

# blocker <titre> <ok> <conseil> <requête> : toute ligne trouvée empêcherait le démarrage
blocker() {
    local rows
    rows=$(query -At "SELECT COUNT(*) FROM ($4) r") || fail "Contrôle impossible : $1"
    if [ "$rows" -eq 0 ]; then
        echo "✅ $2"
        return
    fi
    BLOCKERS=$((BLOCKERS + 1))
    echo "❌ $1 : $rows"
    query -Ppager=off "$4"
    echo "   → $3"
}

check_startup() {
    echo
    echo "== 2. Ce qui empêcherait l'API de démarrer"

    blocker "Comptes agent ou contrôleur qui partagent un téléphone" \
        "Aucun téléphone en double chez les agents et contrôleurs" \
        "Gardez un seul compte par numéro, ou corrigez les numéros." "
        SELECT u.phone AS telephone, u.role, u.full_name AS nom, o.name AS agence, u.created_at::date AS cree_le, u.id
        FROM users u LEFT JOIN organizations o ON o.id = u.organization_id
        WHERE u.role IN ('agent', 'controller') AND u.phone IN (
            SELECT phone FROM users
            WHERE role IN ('agent', 'controller') AND phone <> ''
            GROUP BY phone HAVING COUNT(*) > 1)
        ORDER BY u.phone, u.created_at"

    blocker "Sièges vendus deux fois sur le même voyage" \
        "Aucun siège vendu deux fois" \
        "Changez le siège d'un des passagers." "
        SELECT j.departure_date AS date, t.seat_number AS siege, t.passenger_name AS passager, t.passenger_phone AS telephone, t.id
        FROM tickets t JOIN journeys j ON j.id = t.journey_id
        WHERE t.status NOT IN ('cancelled', 'refunded') AND (t.journey_id, t.seat_number) IN (
            SELECT journey_id, seat_number FROM tickets
            WHERE status NOT IN ('cancelled', 'refunded')
            GROUP BY journey_id, seat_number HAVING COUNT(*) > 1)
        ORDER BY j.departure_date, t.journey_id, t.seat_number"
}

check_payments() {
    echo
    echo "== 3. Paiements encaissés sans billet"

    # Une réservation n'est pas reliée à son paiement : on cherche une réservation du même
    # client pour le même voyage, faite entre ce paiement et le paiement suivant.
    # to_jsonb lit booking_reference sans erreur, que la colonne existe déjà ou non.
    local orphans="
        WITH paid AS (
            SELECT p.*, CASE WHEN p.metadata IS JSON OBJECT THEN p.metadata::jsonb END AS meta
            FROM payments p
            WHERE p.status = 'SUCCESS' AND COALESCE(to_jsonb(p)->>'booking_reference', 'LEGACY') = 'LEGACY'
        ), numbered AS (
            SELECT *, LEAD(created_at, 1, 'infinity') OVER (
                PARTITION BY meta->>'journey_id', meta->>'guest_name' ORDER BY created_at) AS next_payment
            FROM paid
        )
        SELECT n.created_at::timestamp(0) AS paye_le, n.reference, n.order_number AS commande_flexpay,
               n.amount AS montant, n.currency AS devise, n.meta->>'guest_name' AS client,
               n.meta->>'guest_phone' AS telephone, jsonb_array_length(CASE
                   WHEN jsonb_typeof(n.meta->'passengers') = 'array' THEN n.meta->'passengers' END) AS places
        FROM numbered n
        WHERE NOT EXISTS (
            SELECT 1 FROM bookings b JOIN tickets t ON t.booking_id = b.id
            WHERE t.journey_id::text = n.meta->>'journey_id' AND b.guest_name = n.meta->>'guest_name'
              AND to_jsonb(b)->>'payment_method' IS DISTINCT FROM 'cash'
              AND b.created_at >= n.created_at AND b.created_at < n.next_payment)
        ORDER BY n.created_at"

    local rows
    rows=$(query -At "SELECT COUNT(*) FROM ($orphans) r") || fail "Contrôle des paiements impossible."
    if [ "$rows" -eq 0 ]; then
        echo "✅ Chaque paiement encaissé a une réservation"
    else
        echo "⚠️  Paiements à vérifier : $rows"
        query -Ppager=off "$orphans"
        echo "   → Comparez avec votre compte FlexPay, puis donnez un billet ou remboursez."
        echo "     La nouvelle version ne traitera pas ces anciens paiements toute seule."
    fi

    local pending
    pending=$(query -At "SELECT COUNT(*) FROM payments WHERE status = 'PENDING' AND order_number <> ''") \
        || fail "Contrôle des paiements en attente impossible."
    if [ "$pending" -gt 0 ]; then
        echo "ℹ️  Paiements encore en attente : $pending"
        echo "   Au démarrage, la nouvelle version demandera leur état à FlexPay. Ceux qui ont été"
        echo "   payés donneront un billet, avec un message WhatsApp au client."
    fi
}

main() {
    find_database
    backup
    check_startup
    check_payments
    echo
    if [ "$BLOCKERS" -gt 0 ]; then
        echo "❌ NE DÉPLOYEZ PAS ENCORE : corrigez les points marqués ❌ dans la partie 2, puis relancez."
        exit 1
    fi
    echo "✅ Rien n'empêche le déploiement dans ce qui a été contrôlé."
}

mkdir -p "$BACKUP_DIR"
main 2>&1 | tee "$BACKUP_DIR/rapport_$DATE.txt"
