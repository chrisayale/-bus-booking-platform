// THIS IS A TEST TO SEE IF THE FILE IS BEING UPDATED CORRECTLY

package whatsapp
import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"unicode"

	"github.com/bus-booking/BE-bus-booking-platform/internal/payments"
	"github.com/bus-booking/BE-bus-booking-platform/internal/utils"
	"go.mau.fi/whatsmeow/types"
)

// CleanPhoneNumber removes all non-digit characters and ensures the number starts with the DRC country code (243).
func CleanPhoneNumber(phone string) string {
	// Remove all non-digit characters
	var digits string
	for _, char := range phone {
		if unicode.IsDigit(char) {
			digits += string(char)
		}
	}

	// If the number starts with '0', assume it's a local DRC number and replace the leading '0' with '243'
	if len(digits) > 0 && digits[0] == '0' {
		digits = "243" + digits[1:]
	}

	// If the number does not start with '243', prepend '243' (assuming it's a local number without the leading zero)
	if !strings.HasPrefix(digits, "243") {
		digits = "243" + digits
	}

	return digits
}

// FlexPay est le provider de paiement utilisé pour le bot WhatsApp.
var FlexPay *payments.FlexPayProvider

// PendingBookingMetadata est sérialisé en JSON dans payments.metadata
type PendingBookingMetadata struct {
	JourneyID   string           `json:"journey_id"`
	GuestName   string           `json:"guest_name"`
	GuestEmail  string           `json:"guest_email"`
	GuestPhone  string           `json:"guest_phone"`
	Passengers  []PassengerDraft `json:"passengers"`
	PaymentType string           `json:"payment_type"` // "carte" ou "mobile money"
	ClassID     string           `json:"class_id,omitempty"` // for bateau class selection
	// RecipientJID is the exact JID/LID of the WhatsApp user for sending notifications
	RecipientJID string           `json:"recipient_jid,omitempty"`
}

// InitiateOnlinePayment initie un paiement par carte bancaire via l'API REST FlexPay
func InitiateOnlinePayment(journeyID string, journey JourneyResult, passengers []PassengerDraft, phone string, currency string, recipientJID string, flexPayPhone string, classID string) (redirectURL string, reference string, err error) {
	if FlexPay == nil {
		return "", "", fmt.Errorf("FlexPay non configuré")
	}

	if DB == nil {
		return "", "", fmt.Errorf("DB non configuré")
	}

	if err := checkSeatsAvailable(journeyID, classID, len(passengers)); err != nil {
		return "", "", err
	}
	totalAmount, currencyCode, err := amountDue(journey.Price, len(passengers), currency)
	if err != nil {
		return "", "", err
	}

	reference, err = utils.GenerateReference()
	if err != nil {
		return "", "", err
	}

	meta := PendingBookingMetadata{
		JourneyID:   journeyID,
		GuestName:   passengers[0].Name,
		GuestEmail:  fmt.Sprintf("whatsapp+%s@ayaletrans.local", phone),
		GuestPhone:  CleanPhoneNumber(phone),
		Passengers:  passengers,
		PaymentType: "carte",
		ClassID:     classID,
		RecipientJID: recipientJID,
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return "", "", err
	}

	description := "Billet(s) bus - " + reference

	if _, err = payments.CreatePendingPayment(DB, reference, totalAmount, currencyCode, payments.MethodCard, description, string(metaJSON)); err != nil {
		return "", "", err
	}

	// Appel à l'API REST FlexPay pour les paiements par carte (type "2") via le provider
	req := payments.CardPaymentRequest{
		Merchant:    FlexPay.Merchant,
		Type:        "2", // Type "2" pour les paiements par carte
		Reference:   reference,
		Amount:      fmt.Sprintf("%.2f", totalAmount),
		Currency:    currencyCode,
		CallbackURL: AppURL + "/api/payments/flexpay/callback",
		ApproveURL:  AppURL + "/api/payments/flexpay/approve",
		CancelURL:   AppURL + "/api/payments/flexpay/cancel",
		DeclineURL:  AppURL + "/api/payments/flexpay/decline",
	}
	// Log the URL values for debugging
	log.Printf("[FLEXPAY] Debug URLs - Callback: %s, Approve: %s, Cancel: %s, Decline: %s",
		AppURL+"/api/payments/flexpay/callback",
		AppURL+"/api/payments/flexpay/approve",
		AppURL+"/api/payments/flexpay/cancel",
		AppURL+"/api/payments/flexpay/decline")
	// Additional debug logging for AppURL
	log.Printf("[FLEXPAY] Debug AppURL value: %s", AppURL)

	// Log the exact JSON payload sent to FlexPay for inspection
	data, err := json.Marshal(req)
	if err != nil {
		return "", "", err
	}
	log.Printf("[FLEXPAY] Sending payload for reference %s: %s", reference, string(data))

	// Utiliser la méthode CreateCardPayment du provider
	flexPayResp, err := FlexPay.CreateCardPayment(req)
	if err != nil {
		return "", "", err
	}

	// Log the request payload sent to FlexPay for debugging (response logged in CreateCardPayment)
	log.Printf("[FLEXPAY] Request payload for reference %s: %s", reference, string(data))

	var result struct {
		Code        string `json:"code"`
		Message     string `json:"message"`
		URL         string `json:"url,omitempty"`
		OrderNumber string `json:"orderNumber,omitempty"`
	}
	result.Code = flexPayResp.Code
	result.Message = flexPayResp.Message
	result.URL = flexPayResp.URL
	result.OrderNumber = flexPayResp.OrderNumber

	if result.Code != "0" {
		return "", "", fmt.Errorf("FlexPay a refusé la demande: %s", result.Message)
	}

	if err := payments.SetOrderNumber(DB, reference, result.OrderNumber); err != nil {
		return "", "", err
	}

	// Start background goroutine to monitor payment timeout (5 minutes)
	go StartOrderStatusPoller(reference, result.OrderNumber)

	return result.URL, reference, nil
}

// InitiateMobileMoneyPayment initie un paiement Mobile Money via FlexPay (Push USSD)
func InitiateMobileMoneyPayment(journeyID string, journey JourneyResult, passengers []PassengerDraft, mobileMoneyPhone string, guestPhone string, currency string, recipientJID string, classID string) (redirectURL string, reference string, err error) {
	log.Printf("[DEBUG] Entrée dans InitiateMobileMoneyPayment pour le numéro %s", mobileMoneyPhone)

	if FlexPay == nil {
		log.Printf("[ERROR] FlexPay est nil dans le package whatsapp !")
		return "", "", fmt.Errorf("FlexPay non configuré")
	}

	if DB == nil {
		log.Printf("[ERROR] La base de données (DB) est nil dans le package whatsapp !")
		return "", "", fmt.Errorf("DB non configuré")
	}

	log.Printf("[DEBUG] DB et FlexPay OK, calcul des montants...")

	if err := checkSeatsAvailable(journeyID, classID, len(passengers)); err != nil {
		return "", "", err
	}
	totalAmount, currencyCode, err := amountDue(journey.Price, len(passengers), currency)
	if err != nil {
		return "", "", err
	}

	reference, err = utils.GenerateReference()
	if err != nil {
		log.Printf("[ERROR] Échec de génération de la référence: %v", err)
		return "", "", err
	}

	meta := PendingBookingMetadata{
		JourneyID:   journeyID,
		GuestName:   passengers[0].Name,
		GuestEmail:  fmt.Sprintf("whatsapp+%s@ayaletrans.local", guestPhone),
		GuestPhone:  CleanPhoneNumber(guestPhone),
		Passengers:  passengers,
		PaymentType: "mobile money",
		ClassID:     classID,
		RecipientJID: recipientJID,
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		log.Printf("[ERROR] Échec du marshal metadata: %v", err)
		return "", "", err
	}

	description := "Billet(s) bus - " + reference

	log.Printf("[DEBUG] Enregistrement du paiement en attente dans la DB (ref: %s)...", reference)
	if _, err = payments.CreatePendingPayment(DB, reference, totalAmount, currencyCode, "mobile money", description, string(metaJSON)); err != nil {
		log.Printf("[ERROR] Échec CreatePendingPayment: %v", err)
		return "", "", err
	}

	log.Printf("[DEBUG] Appel de l'API FlexPay CreateMobilePayment...")

	// Clean and validate the mobile money phone number
	originalPhone := mobileMoneyPhone
	cleanedPhone := CleanPhoneNumber(mobileMoneyPhone)
	log.Printf("[DEBUG] Numéro de téléphone original: %s, numéro nettoyé: %s", originalPhone, cleanedPhone)

	res, err := FlexPay.CreateMobilePayment(payments.MobilePaymentRequest{
		Reference:   reference,
		Phone:       cleanedPhone, // Use cleaned phone number to ensure correct format
		Amount:      fmt.Sprintf("%.2f", totalAmount),
		Currency:    currencyCode,
		CallbackURL: AppURL + "/api/payments/flexpay/callback",
	})
	if err != nil {
		log.Printf("[ERROR] Échec de l'appel HTTP FlexPay: %v", err)
		return "", "", err
	}

	log.Printf("[DEBUG] Réponse FlexPay reçue, code: %s, message: %s", res.Code, res.Message)
	if res.Code != "0" {
		return "", "", fmt.Errorf("FlexPay a refusé la demande Mobile Money: %s", res.Message)
	}

	if res.OrderNumber != "" {
		if err := payments.SetOrderNumber(DB, reference, res.OrderNumber); err != nil {
			log.Printf("[ERROR] Échec SetOrderNumber: %v", err)
			return "", "", err
		}
	}

	// Start background goroutine to monitor payment timeout (5 minutes)
	go StartOrderStatusPoller(reference, res.OrderNumber)

	log.Printf("[DEBUG] InitiateMobileMoneyPayment terminé avec succès pour la référence %s", reference)
	return res.Message, reference, nil
}

// handlePaymentExpiration gère l'expiration d'un paiement en envoyant une notification
// et en mettant à jour l'état de la session. Cette fonction est centralisée pour éviter
// la duplication du code entre StartOrderStatusPoller et StartPaymentTimeoutWorker.
func handlePaymentExpiration(reference string, orderNumber string) {
	// Get the payment to extract metadata for notification
	payment, err := payments.GetByOrderNumber(DB, orderNumber)
	if err != nil || !payment.Metadata.Valid || payment.Metadata.String == "" {
		log.Printf("[PAYMENT EXPIRATION] Could not retrieve payment metadata for reference %s: %v", reference, err)
		return
	}

	var pendingMeta PendingBookingMetadata
	if err := json.Unmarshal([]byte(payment.Metadata.String), &pendingMeta); err != nil {
		log.Printf("[PAYMENT EXPIRATION] Failed to unmarshal metadata for reference %s: %v", reference, err)
		return
	}

	// Use RecipientJID if available (exact JID/LID from user's session)
	var jid types.JID
	if pendingMeta.RecipientJID != "" {
		jidStr := strings.TrimSpace(pendingMeta.RecipientJID)
		if jidStr != "" {
			parsedJID, err := types.ParseJID(jidStr)
			if err == nil {
				jid = parsedJID
			} else {
				log.Printf("[PAYMENT EXPIRATION] Failed to parse RecipientJID '%s': %v", pendingMeta.RecipientJID, err)
			}
		}
	}
	// Fallback to building JID from phone number if RecipientJID is not available or invalid
	if jid.IsEmpty() {
		cleanedPhone := CleanPhoneNumber(pendingMeta.GuestPhone)
		// Validate cleanedPhone: must be exactly 12 digits for DRC format (243xxxxxxxxx)
		if len(cleanedPhone) == 12 {
			// Check session state and send expiration message only if not already sent
			s := getSession(cleanedPhone)
			if !s.NotificationSent {
				// If this is a retry that has expired/failed, immediately cancel and return to main menu
				if s.HasRetried {
					// Reset session completely
					resetSession(cleanedPhone)
					// Send specific cancellation message for retry failure
					message := "⌛ Le délai de la relance a expiré. La transaction est annulée."
					jid = types.NewJID(cleanedPhone, "s.whatsapp.net")
					SendText(jid, message)
					return
				}

				// Normal expiration handling (first timeout)
				s.NotificationSent = true
				s.Step = StepPaymentExpired
				s.PaymentError = "Le temps alloué pour le paiement est expiré"
				saveSession(cleanedPhone, s)
				jid = types.NewJID(cleanedPhone, "s.whatsapp.net")
				var message string
				if s.HasRetried {
					message = "😔 Le temps alloué pour le paiement est expiré. Votre transaction a été automatiquement annulée.\n\n❌ Nombre maximum de relances atteint. La réservation a été annulée."
				} else {
					message = "😔 Le temps alloué pour le paiement est expiré. Votre transaction a été automatiquement annulée.\n\nChoisissez une option :\n1️⃣ Relancer le paiement\n2️⃣ Annuler / Retour au menu principal"
				}
				SendText(jid, message)
			}
		} else {
			log.Printf("[PAYMENT EXPIRATION] Invalid cleanedPhone for JID creation: %s", cleanedPhone)
		}
	}

	if !jid.IsEmpty() {
		// Check session state and send expiration message only if not already sent
		// We need to get the session again since we might have built the jid from RecipientJID
		var phone string
		if pendingMeta.RecipientJID != "" && !jid.IsEmpty() {
			// Extract phone from JID (format: 243xxxxxxxxx@s.whatsapp.net)
			jidStr := jid.String()
			if atIdx := strings.Index(jidStr, "@"); atIdx > 0 {
				phone = jidStr[:atIdx]
			}
		} else {
			phone = CleanPhoneNumber(pendingMeta.GuestPhone)
		}

		if phone != "" {
			s := getSession(phone)
			if !s.NotificationSent {
				// If this is a retry that has expired/failed, immediately cancel and return to main menu
				if s.HasRetried {
					// Reset session completely
					resetSession(phone)
					// Send specific cancellation message for retry failure
					message := "⌛ Le délai de la relance a expiré. La transaction est annulée."
					SendText(jid, message)
					return
				}

				// Normal expiration handling (first timeout)
				s.NotificationSent = true
				s.Step = StepPaymentExpired
				s.PaymentError = "Le temps alloué pour le paiement est expiré"
				saveSession(phone, s)
				message := "😔 Le temps alloué pour le paiement est expiré. Votre transaction a été automatiquement annulée.\n\nChoisissez une option :\n1️⃣ Relancer le paiement\n2️⃣ Annuler / Retour au menu principal"
				if s.HasRetried {
					message = "😔 Le temps alloué pour le paiement est expiré. Votre transaction a été automatiquement annulée.\n\n❌ Nombre maximum de relances atteint. La réservation a été annulée."
				}
				SendText(jid, message)
			}
		}
	}
}

// mapPaymentType maps the legacy payment type string to the new payment method values
func mapPaymentType(paymentType string) string {
	switch paymentType {
	case "carte":
		return "card"
	case "mobile money":
		return "mobile_money"
	case "cash":
		return "cash"
	default:
		return "mobile_money" // default for backward compatibility
	}
}
