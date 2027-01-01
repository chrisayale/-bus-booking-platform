package payments

import (
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
)

// Statuts possibles (doivent correspondre au CHECK constraint de la migration 009_payments.sql)
const (
	StatusPending   = "PENDING"
	StatusSuccess   = "SUCCESS"
	StatusFailed    = "FAILED"
	StatusCancelled = "CANCELLED"
	StatusExpired   = "EXPIRED"
)

// Moyens de paiement (colonne payment_method)
const (
	MethodMobileMoney = "MOBILE_MONEY"
	MethodCard        = "CARD"
	MethodCash        = "CASH"
)

// Payment correspond à une ligne de la table `payments`.
type Payment struct {
	ID                string         `db:"id" json:"id"`
	UserID            sql.NullString `db:"user_id" json:"user_id,omitempty"`
	Reference         string         `db:"reference" json:"reference"`
	OrderNumber       sql.NullString `db:"order_number" json:"order_number,omitempty"`
	ProviderReference sql.NullString `db:"provider_reference" json:"provider_reference,omitempty"`
	Amount            float64        `db:"amount" json:"amount"`
	Currency          string         `db:"currency" json:"currency"`
	PaymentMethod     string         `db:"payment_method" json:"payment_method"`
	Status            string         `db:"status" json:"status"`
	Description       sql.NullString `db:"description" json:"description,omitempty"`
	CallbackData      sql.NullString `db:"callback_data" json:"-"`
	Metadata          sql.NullString `db:"metadata" json:"-"`
	// BookingReference is set once tickets have been issued for this payment
	BookingReference  sql.NullString `db:"booking_reference" json:"booking_reference,omitempty"`
	CreatedAt         time.Time      `db:"created_at" json:"created_at"`
	UpdatedAt         time.Time      `db:"updated_at" json:"updated_at"`
}

// CreatePendingPayment insère une nouvelle ligne en statut PENDING, avant même
// d'appeler FlexPay. `metadata` doit contenir le JSON sérialisé des infos
// voyage/passagers en attente (pour créer le billet seulement après succès).
func CreatePendingPayment(db *sqlx.DB, reference string, amount float64, currency, paymentMethod, description, metadata string) (*Payment, error) {
	var p Payment
	err := db.QueryRowx(`
		INSERT INTO payments (reference, amount, currency, payment_method, status, description, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, user_id, reference, order_number, provider_reference, amount, currency,
			payment_method, status, description, callback_data, metadata, created_at, updated_at`,
		reference, amount, currency, paymentMethod, StatusPending, description, metadata,
	).StructScan(&p)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// RecordCash enregistre le paiement en espèces de toute une réservation et valide ses
// billets. À appeler dans une transaction qui a verrouillé la réservation.
func RecordCash(tx *sqlx.Tx, bookingID, bookingReference string, amount float64) error {
	if _, err := tx.Exec(`UPDATE bookings SET status = 'confirmed', payment_method = 'cash', updated_at = NOW() WHERE id = $1`, bookingID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO payments (reference, amount, currency, payment_method, status, description, booking_reference)
		VALUES ($1, $2, 'USD', 'CASH', 'SUCCESS', 'Paiement espèces au guichet', $3)
		ON CONFLICT (reference) DO UPDATE SET amount = EXCLUDED.amount, status = 'SUCCESS', updated_at = NOW()`,
		bookingReference+"_cash", amount, bookingReference); err != nil {
		return err
	}
	_, err := tx.Exec(`
		UPDATE tickets SET payment_validated = TRUE, updated_at = NOW()
		WHERE booking_id = $1 AND status NOT IN ('cancelled', 'refunded')`, bookingID)
	return err
}

// SetOrderNumber enregistre l'orderNumber renvoyé par FlexPay juste après CreatePayment.
func SetOrderNumber(db *sqlx.DB, reference, orderNumber string) error {
	_, err := db.Exec(`
		UPDATE payments SET order_number = $1, updated_at = NOW() WHERE reference = $2`,
		orderNumber, reference)
	return err
}

// GetByReference retrouve un paiement par sa référence interne.
func GetByReference(db *sqlx.DB, reference string) (*Payment, error) {
	var p Payment
	err := db.Get(&p, `SELECT * FROM payments WHERE reference = $1`, reference)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// GetByOrderNumber retrouve un paiement par l'orderNumber FlexPay (utilisé par le callback).
func GetByOrderNumber(db *sqlx.DB, orderNumber string) (*Payment, error) {
	var p Payment
	err := db.Get(&p, `SELECT * FROM payments WHERE order_number = $1`, orderNumber)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// MarkFulfilled passe un paiement en SUCCESS et le lie à la réservation émise. À appeler
// dans la transaction qui crée la réservation.
func MarkFulfilled(tx *sqlx.Tx, id, bookingReference, providerReference, rawCallbackBody string) error {
	_, err := tx.Exec(`
		UPDATE payments
		SET status = $1, booking_reference = $2,
			provider_reference = COALESCE(NULLIF($3, ''), provider_reference),
			callback_data = COALESCE(NULLIF($4, ''), callback_data), updated_at = NOW()
		WHERE id = $5`,
		StatusSuccess, bookingReference, providerReference, rawCallbackBody, id)
	return err
}

// MarkPaidWithoutBooking enregistre un paiement reçu dont le billet n'a pas pu être créé.
// Renvoie true seulement la première fois, pour ne prévenir le client qu'une fois.
func MarkPaidWithoutBooking(db *sqlx.DB, id, providerReference, rawCallbackBody string) (bool, error) {
	return changed(db.Exec(`
		UPDATE payments
		SET status = $1,
			provider_reference = COALESCE(NULLIF($2, ''), provider_reference),
			callback_data = COALESCE(NULLIF($3, ''), callback_data), updated_at = NOW()
		WHERE id = $4 AND status <> $1 AND booking_reference IS NULL`,
		StatusSuccess, providerReference, rawCallbackBody, id))
}

// MarkFailed passe un paiement en attente en FAILED. Un paiement déjà traité n'est jamais
// modifié ; renvoie true si le statut a changé.
func MarkFailed(db *sqlx.DB, orderNumber, rawCallbackBody string) (bool, error) {
	return changed(db.Exec(`
		UPDATE payments
		SET status = $1, callback_data = $2, updated_at = NOW()
		WHERE order_number = $3 AND status = $4`,
		StatusFailed, rawCallbackBody, orderNumber, StatusPending))
}

// MarkExpired passe un paiement en attente en EXPIRED (délai de paiement dépassé).
// Renvoie true si le statut a changé.
func MarkExpired(db *sqlx.DB, id string) (bool, error) {
	return changed(db.Exec(`
		UPDATE payments SET status = $1, updated_at = NOW() WHERE id = $2 AND status = $3`,
		StatusExpired, id, StatusPending))
}

func changed(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
