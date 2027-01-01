package whatsapp

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	_ "image/jpeg" // photos sent by customers
	_ "image/png"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bus-booking/BE-bus-booking-platform/internal/models"
	"github.com/tuotoo/qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const welcomeMenu = `Bienvenue sur GUV (Guichet unique des voyages) 🚌

1️⃣ Recherche directe de voyages
2️⃣ Recherche par agence
3️⃣ Créer une agence
4️⃣ Mes billets / Guichet
5️⃣ Aide & Assistance

Répondez avec le numéro de votre choix.`

const (
	helpText   = "📞 Pour toute assistance ou information, notre service client est à votre disposition :\n- Ligne directe & WhatsApp : +243974645174\n- Email : ayaletrans@gmail.com\n\nTapez *menu* pour revenir au menu principal."
	navigation = "\n\n↩️ *0* : retour   🏠 *menu* : accueil"
	badPhone   = "❌ Numéro de téléphone invalide. Exemple : 0974000000 ou 243974000000."
	badDate    = "❌ Date invalide. Essayez par exemple 13/09/2026 ou 13 septembre 2026."
	pastDate   = "❌ Cette date est déjà passée. Entrez une autre date."
)

// zone is the time in Goma and Bukavu. The server runs in UTC.
var zone = time.FixedZone("CAT", 2*60*60)

func today() string     { return time.Now().In(zone).Format("2006-01-02") }
func yesterday() string { return time.Now().In(zone).AddDate(0, 0, -1).Format("2006-01-02") }
func localNow() string  { return time.Now().In(zone).Format("2006-01-02 15:04:05") }

// GetRealPhoneNumber returns the phone number behind a WhatsApp address, or the address
// itself when WhatsApp hides the number.
func GetRealPhoneNumber(client *whatsmeow.Client, jid types.JID) string {
	if jid.Server == types.HiddenUserServer && client != nil && client.Store != nil && client.Store.LIDs != nil {
		pnJID, err := client.Store.LIDs.GetPNForLID(context.Background(), jid)
		if err == nil && !pnJID.IsEmpty() && pnJID.Server == types.DefaultUserServer {
			return pnJID.User
		}
	}
	return jid.User
}

// ======================== CONVERSATIONS ========================

// Each customer has a queue: their messages and payment results are handled one at a
// time and in order, while a slow payment request does not hold up other customers.
var queues = map[string][]func(){}
var queuesMu sync.Mutex

func enqueue(key string, task func()) {
	queuesMu.Lock()
	defer queuesMu.Unlock()
	waiting, running := queues[key]
	queues[key] = append(waiting, task)
	if !running {
		go runQueue(key)
	}
}

func runQueue(key string) {
	for {
		queuesMu.Lock()
		if len(queues[key]) == 0 {
			delete(queues, key)
			queuesMu.Unlock()
			return
		}
		task := queues[key][0]
		queues[key] = queues[key][1:]
		queuesMu.Unlock()

		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[ERROR] Conversation %s interrompue : %v", key, r)
				}
			}()
			task()
		}()
	}
}

// inConversation runs a task on the customer's session, after what is already queued.
func inConversation(jid types.JID, task func(s *Session)) {
	key := GetRealPhoneNumber(Client, jid)
	enqueue(key, func() { task(getSession(key)) })
}

func RegisterHandlers() {
	log.Printf("[INFO] Registering WhatsApp event handlers")
	Client.AddEventHandler(func(evt interface{}) {
		// DEBUG: Log ALL events received
		log.Printf("[WHATSAPP-EVENT] Received event type: %T", evt)

		switch v := evt.(type) {
		case *events.Message:
			// DEBUG: Log ALL incoming message events with full details
			log.Printf("[WHATSAPP-DEBUG] Received message event from %s (IsFromMe: %v, MessageType: %T, Timestamp: %v, IsGroup: %v)",
				v.Info.Sender.User, v.Info.IsFromMe, v.Message, v.Info.Timestamp, v.Info.IsGroup)

			// Log the raw message structure for debugging
			if v.Message != nil {
				msgType := "unknown"
				if v.Message.GetConversation() != "" {
					msgType = "conversation"
				} else if v.Message.GetExtendedTextMessage() != nil {
					msgType = "extendedText"
				} else if v.Message.GetImageMessage() != nil {
					msgType = "image"
				} else if v.Message.GetDocumentMessage() != nil {
					msgType = "document"
				} else if v.Message.GetVideoMessage() != nil {
					msgType = "video"
				} else if v.Message.GetAudioMessage() != nil {
					msgType = "audio"
				} else if v.Message.GetStickerMessage() != nil {
					msgType = "sticker"
				} else if v.Message.GetLocationMessage() != nil {
					msgType = "location"
				} else if v.Message.GetContactMessage() != nil {
					msgType = "contact"
				} else if v.Message.GetButtonsResponseMessage() != nil {
					msgType = "buttonsResponse"
				} else if v.Message.GetListResponseMessage() != nil {
					msgType = "listResponse"
				} else if v.Message.GetTemplateMessage() != nil {
					msgType = "template"
				} else if v.Message.GetReactionMessage() != nil {
					msgType = "reaction"
				} else if v.Message.GetPollCreationMessage() != nil {
					msgType = "pollCreation"
				} else if v.Message.GetPollUpdateMessage() != nil {
					msgType = "pollUpdate"
				}
				log.Printf("[WHATSAPP-DEBUG] Message type: %s, ID: %s, Chat: %s", msgType, v.Info.ID, v.Info.Chat)

				// Log text content if available
				text := extractText(v)
				if text != "" {
					log.Printf("[WHATSAPP-DEBUG] Extracted text: %d characters", len(text))
				}
			} else {
				log.Printf("[WHATSAPP-DEBUG] Message is nil!")
			}

			// Don't return early - let handleIncomingMessage process all message types
			handleIncomingMessage(v)
		case *events.Receipt:
			log.Printf("[WHATSAPP-DEBUG] Receipt event: Type=%s, MessageIDs=%v, Chat=%s", v.Type, v.MessageIDs, v.Chat)
		case *events.Presence:
			log.Printf("[WHATSAPP-DEBUG] Presence event: From=%s, Unavailable=%v", v.From, v.Unavailable)
		case *events.HistorySync:
			log.Printf("[WHATSAPP-DEBUG] HistorySync event received")
		case *events.AppState:
			log.Printf("[WHATSAPP-DEBUG] AppState event received")
		case *events.OfflineSyncCompleted:
			log.Printf("[WHATSAPP-DEBUG] OfflineSyncCompleted event")
		case *events.OfflineSyncPreview:
			log.Printf("[WHATSAPP-DEBUG] OfflineSyncPreview event")
		default:
			log.Printf("[WHATSAPP-DEBUG] Unhandled event type: %T", evt)
		}
	})

	// Also add a handler for connection state changes
	Client.AddEventHandler(func(evt interface{}) {
		if connEvt, ok := evt.(interface{ String() string }); ok {
			log.Printf("[WHATSAPP-CONNECTION] State change: %s", connEvt.String())
		}
	})
}

func handleIncomingMessage(evt *events.Message) {
	if Client == nil {
		log.Printf("[ERROR] WhatsApp client is nil, cannot process message")
		return
	}
	// Private conversations only: no answer in groups, on statuses or in channels
	chat := evt.Info.Chat
	if evt.Info.IsFromMe || evt.Info.IsGroup || chat.Server != types.DefaultUserServer && chat.Server != types.HiddenUserServer {
		return
	}

	// WhatsApp refuses replies to one device of a customer: answer the customer
	sender := evt.Info.Sender.ToNonAD()
	inConversation(sender, func(s *Session) { answer(evt, s, sender) })
}

func answer(evt *events.Message, s *Session, sender types.JID) {
	text := extractText(evt)
	if text == "" {
		msg := evt.Message
		if msg.GetImageMessage() != nil && (s.Step == StepControllerSearch || s.Step == StepControllerResults || s.Step == StepControllerBooking) {
			qr, err := extractQRFromImage(evt)
			if err != nil {
				log.Printf("[CONTROLLER] QR code illisible : %v", err)
				SendText(sender, "⚠️ *Impossible de lire le QR code sur cette photo.*\n\nEnvoyez une photo plus nette et bien éclairée, ou tapez la référence du billet.")
				return
			}
			s.Step = StepControllerSearch // a QR code is always a new search
			text = strings.TrimSpace(qr)
		} else if msg.GetImageMessage() != nil || msg.GetAudioMessage() != nil || msg.GetVideoMessage() != nil || msg.GetDocumentMessage() != nil ||
			msg.GetStickerMessage() != nil || msg.GetLocationMessage() != nil || msg.GetContactMessage() != nil {
			SendText(sender, "🙏 Je ne comprends que les messages écrits.\n\n"+getPromptForStep(s))
			return
		} else {
			return // reactions, deleted messages...
		}
	}

	// Never log the text itself: it can be an agent PIN
	log.Printf("Handling message for phone %s, current step %s, text: %d characters", sender.User, s.Step, len(text))
	SendText(sender, process(sender.User, s, text, sender))
}

func extractText(evt *events.Message) string {
	msg := evt.Message
	for _, text := range []string{
		msg.GetConversation(),
		msg.GetExtendedTextMessage().GetText(),
		msg.GetButtonsResponseMessage().GetSelectedButtonID(),
		msg.GetButtonsResponseMessage().GetSelectedDisplayText(),
		msg.GetListResponseMessage().GetSingleSelectReply().GetSelectedRowID(),
	} {
		if text = strings.TrimSpace(text); text != "" {
			return text
		}
	}
	return ""
}

func extractQRFromImage(evt *events.Message) (string, error) {
	data, err := Client.Download(context.Background(), evt.Message.GetImageMessage())
	if err != nil {
		return "", fmt.Errorf("failed to download image: %w", err)
	}
	return decodeQRCode(data)
}

func decodeQRCode(imageData []byte) (content string, err error) {
	defer func() {
		if r := recover(); r != nil { // the library panics on some photos
			err = fmt.Errorf("QR code decoding failed: %v", r)
		}
	}()
	matrix, err := qrcode.Decode(bytes.NewReader(imageData))
	if err != nil {
		return "", err
	}
	if matrix == nil || matrix.Content == "" {
		return "", fmt.Errorf("no QR code found in image")
	}
	return matrix.Content, nil
}

// ======================== QUESTIONS ========================

// getPromptForStep returns the question of the current step.
func getPromptForStep(s *Session) string {
	if s.Step == StepMenu {
		return welcomeMenu
	}
	if s.Step == StepPaymentCompleted {
		return questionFor(s) // nothing to go back to while paying
	}
	return questionFor(s) + navigation
}

func questionFor(s *Session) string {
	switch s.Step {
	case StepSearchOrigin:
		return "🏁 Lieu de départ ?"
	case StepSearchDestination:
		return "🎯 Lieu de destination ?"
	case StepSearchDateChoice, StepAgencyDateChoice:
		return "📅 Quelle date ?\n\n1️⃣ Aujourd'hui\n2️⃣ Saisir une date\n\nRépondez avec le numéro de votre choix."
	case StepSearchDate, StepAgencyDateInput:
		return "📅 Entrez la date du voyage (ex : 13/09/2026 ou 13 septembre 2026)."
	case StepSearchResults, StepAgencyVoyages:
		return formatPaginatedResults(s)
	case StepClassChoice:
		return formatClassChoice(s.SelectedJourney.Classes)
	case StepSeatsCount:
		return "💺 Combien de sièges voulez-vous réserver ? (1 à 10)"
	case StepPassengerName:
		return fmt.Sprintf("👤 Passager %d/%d — Nom complet ?", s.CurrentPassengerIndex+1, s.SeatsNeeded)
	case StepPassengerPhone:
		return fmt.Sprintf("📱 Passager %d/%d — Numéro de téléphone ? (ou tapez * pour passer)", s.CurrentPassengerIndex+1, s.SeatsNeeded)
	case StepConfirm:
		return buildConfirmSummary(s)
	case StepPaymentMethodChoice:
		return "💳 Comment voulez-vous payer ?\n\n1️⃣ Payer en espèces au guichet\n2️⃣ Mobile Money (Airtel, M-Pesa, Orange, AfriMoney)\n3️⃣ Payer par carte (Visa, Mastercard)\n\nRépondez avec le numéro de votre choix."
	case StepCurrencyChoice:
		return "💰 Quelle devise souhaitez-vous utiliser pour le paiement ?\n\n1️⃣ USD (Dollars)\n2️⃣ CDF (Franc congolais)\n\nRépondez avec le numéro de votre choix."
	case StepPhonePaymentChoice:
		return "📱 Quel numéro Mobile Money va payer ?\n\n1️⃣ Mon numéro WhatsApp\n2️⃣ Un autre numéro\n\nRépondez avec le numéro de votre choix."
	case StepFlexPayPhoneInput:
		return "📱 Entrez le numéro Mobile Money qui va payer (ex : 0974000000 ou 243974000000)."
	case StepPaymentProcessing:
		amount, currency, err := amountDue(s.SelectedJourney.Price, len(s.Passengers), s.Currency)
		if err != nil {
			log.Printf("[ERROR] Montant à payer : %v", err)
			return "❌ Impossible de calculer le montant à payer pour le moment."
		}
		payer := "• Moyen de paiement : carte bancaire"
		if s.PaymentMethod != "card" {
			payer = "• Numéro de paiement : " + s.PaymentPhone
		}
		return fmt.Sprintf("💳 *Confirmation du paiement*\n\n• Montant : %.2f %s\n%s\n\nVoulez-vous valider le paiement ?\n\n1️⃣ Oui (lancer le paiement)\n2️⃣ Non (annuler)", amount, currency, payer)
	case StepPaymentCompleted:
		if s.PaymentMethod == "card" {
			return "💳 Payez par carte sur cette page sécurisée, dans les 5 minutes :\n" + s.PaymentURL + "\n\n⏳ Vous recevrez votre billet ici dès que le paiement sera confirmé."
		}
		return fmt.Sprintf("📱 Une demande de paiement a été envoyée au numéro %s.\n🔒 Saisissez votre code PIN Mobile Money sur ce téléphone, dans les 5 minutes. Ne l'écrivez jamais ici.\n⏳ Vous recevrez votre billet ici dès que le paiement sera confirmé.", s.PaymentPhone)
	case StepPaymentFailed, StepPaymentExpired:
		return s.PaymentError + "\n\n1️⃣ Relancer le paiement\n2️⃣ Annuler la réservation\n\nTapez *0* pour changer de moyen de paiement."
	case StepAgencyChoice:
		return formatAgencyList(s)
	case StepAgencyMenu:
		return fmt.Sprintf("🏢 *%s*\n\n1️⃣ Voir les voyages d'une date\n2️⃣ Rechercher un trajet\n\nRépondez avec le numéro de votre choix.", s.SelectedAgency.Name)
	case StepAgencyName:
		return "🏢 Nom de l'agence ?"
	case StepAgencyManagerName:
		return "👔 Nom complet du responsable ?"
	case StepAgencyAddress:
		return "📍 Ville / Adresse ?"
	case StepAgencyContactPhone:
		return "📞 Numéro WhatsApp officiel de l'agence ?"
	case StepAgencyConfirm:
		return fmt.Sprintf("✅ Vérifiez les informations de l'agence :\n\nNom de l'agence : %s\nResponsable : %s\nAdresse : %s\nTéléphone : %s\n\nConfirmez-vous ? (oui/non)", s.AgencyName, s.ManagerName, s.Address, s.ContactPhone)
	case StepPasswordChangeMenu:
		return "🔑 Voulez-vous changer votre mot de passe ?\n\n1️⃣ Oui\n2️⃣ Pas maintenant\n\nRépondez avec le numéro de votre choix."
	case StepVerificationMenu:
		return "🎫 *Mes billets / Guichet*\n\n1️⃣ Voir mes billets\n2️⃣ Guichet contrôleur (agents)\n\nRépondez avec le numéro de votre choix."
	case StepSelectTicketDetails:
		return formatMyTickets(s.Tickets)
	case StepControllerEnterPin:
		return "👮 *Guichet contrôleur*\n\nSaisissez votre code PIN agent :"
	case StepControllerSearch:
		return "🔎 *Quel billet ?*\n\nEnvoyez la photo du QR code, ou tapez la référence, le téléphone ou le nom du passager."
	}
	return "Tapez *menu* pour revenir au menu principal."
}

// ======================== STEPS ========================

func yes(answer string) bool { return answer == "1" || answer == "oui" || answer == "o" }
func no(answer string) bool  { return answer == "2" || answer == "non" || answer == "n" }

// process answers one message and moves the session to its next step.
func process(phone string, s *Session, text string, sender types.JID) string {
	if Client == nil {
		log.Printf("[ERROR] WhatsApp client is nil in process()")
		return "❌ Service temporairement indisponible. Veuillez réessayer dans quelques instants."
	}

	s.UserPhone = GetRealPhoneNumber(Client, sender)
	// "1️⃣" is a digit followed by two invisible characters
	text = strings.TrimSpace(strings.NewReplacer("\uFE0F", "", "\u20E3", "", "🔟", "10").Replace(text))
	lower := strings.ToLower(text)

	idle := !s.LastActivity.IsZero() && time.Since(s.LastActivity) > sessionTimeout
	s.LastActivity = time.Now()
	if idle && s.Step != StepMenu && s.Step != StepPasswordChangeMenu {
		s.reset()
		return "⌛ Votre demande précédente a expiré.\n\n" + welcomeMenu
	}

	paying := s.Step == StepPaymentCompleted
	switch {
	case lower == "menu" || lower == "annuler":
		s.reset()
		if paying {
			return "⚠️ Un paiement est en cours. Ne le validez pas si vous n'en voulez plus ; si vous le validez, vos billets arriveront ici.\n\n" + welcomeMenu
		}
		return welcomeMenu
	case paying:
		return "⏳ Votre paiement est en cours.\n\n" + getPromptForStep(s)
	case lower == "0" || lower == "retour":
		s.goBack()
		return getPromptForStep(s)
	}

	// again repeats the question after an explanation
	again := func(problem string) string { return problem + "\n\n" + getPromptForStep(s) }
	next := func(step Step) string {
		s.Step = step
		return getPromptForStep(s)
	}
	const badChoice = "❌ Choix invalide."

	switch s.Step {
	case StepMenu:
		switch text {
		case "1":
			s.reset()
			return next(StepSearchOrigin)
		case "2":
			agencies, err := getActiveAgencies()
			if err != nil {
				log.Printf("[ERROR] Agences illisibles : %v", err)
				return again("❌ La liste des agences est indisponible pour le moment.")
			}
			if len(agencies) == 0 {
				return again("ℹ️ Aucune agence n'a de voyage prévu pour le moment.")
			}
			s.reset()
			s.Agencies = agencies
			return next(StepAgencyChoice)
		case "3":
			return next(StepAgencyName)
		case "4":
			return next(StepVerificationMenu)
		case "5":
			return helpText
		}
		return welcomeMenu

	// ---- Search ----
	case StepSearchOrigin:
		s.Origin = text
		return next(StepSearchDestination)

	case StepSearchDestination:
		s.Destination = text
		return next(StepSearchDateChoice)

	case StepAgencyChoice:
		page, choice, problem := chooseFromPages(lower, s.AgencyPage, len(s.Agencies))
		s.AgencyPage = page
		if problem != "" {
			return problem
		}
		if choice < 0 {
			return getPromptForStep(s)
		}
		s.SelectedAgency = s.Agencies[choice]
		s.FilterAgencyID = s.SelectedAgency.ID
		return next(StepAgencyMenu)

	case StepAgencyMenu:
		switch text {
		case "1":
			s.Origin, s.Destination = "", ""
			return next(StepAgencyDateChoice)
		case "2":
			return next(StepSearchOrigin)
		}
		return again(badChoice)

	case StepSearchDateChoice, StepAgencyDateChoice:
		switch text {
		case "1":
			return listJourneys(s, today())
		case "2":
			if s.Step == StepAgencyDateChoice {
				return next(StepAgencyDateInput)
			}
			return next(StepSearchDate)
		}
		return again(badChoice)

	case StepSearchDate, StepAgencyDateInput:
		date := parseDate(text)
		if date == "" {
			return badDate
		}
		if date < today() {
			return pastDate
		}
		return listJourneys(s, date)

	case StepSearchResults, StepAgencyVoyages:
		page, choice, problem := chooseFromPages(lower, s.VoyagePage, len(s.Results))
		s.VoyagePage = page
		if problem != "" {
			return problem
		}
		if choice < 0 {
			return getPromptForStep(s)
		}
		journey := s.Results[choice]
		if journey.VehicleType == "bateau" && len(journey.Classes) == 0 {
			return "❌ Aucune classe n'est en vente sur ce bateau. Choisissez un autre voyage ou tapez *menu*."
		}
		s.ResultsStep = s.Step
		s.SelectedJourney, s.SelectedJourneyID, s.SelectedClassID = journey, journey.ID, ""
		if journey.VehicleType == "bateau" {
			return next(StepClassChoice)
		}
		return next(StepSeatsCount)

	// ---- Booking ----
	case StepClassChoice:
		choice, err := strconv.Atoi(text)
		if err != nil || choice < 1 || choice > len(s.SelectedJourney.Classes) {
			return again(badChoice)
		}
		class := s.SelectedJourney.Classes[choice-1]
		if class.AvailableSeats <= 0 {
			return again("❌ Cette classe est complète.")
		}
		s.SelectedClassID = class.ID
		s.SelectedJourney.Price = class.Price
		return next(StepSeatsCount)

	case StepSeatsCount:
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > 10 {
			return again("❌ Entrez un nombre entre 1 et 10.")
		}
		if err := checkSeatsAvailable(s.SelectedJourneyID, s.SelectedClassID, n); err != nil {
			return again("❌ Réservation impossible : " + err.Error() + ".")
		}
		s.SeatsNeeded = n
		s.Passengers = nil
		s.CurrentPassengerIndex = 0
		return next(StepPassengerName)

	case StepPassengerName:
		if !validName(text) {
			return again("❌ Entrez un nom valide, avec des lettres.")
		}
		// After a step back, this name replaces the one given before
		s.Passengers = append(s.Passengers[:s.CurrentPassengerIndex:s.CurrentPassengerIndex], PassengerDraft{Name: text})
		return next(StepPassengerPhone)

	case StepPassengerPhone:
		number := ""
		if text != "*" {
			var ok bool
			if number, ok = normalizePhone(text); !ok {
				return again(badPhone)
			}
		}
		s.Passengers[s.CurrentPassengerIndex].Phone = number
		s.CurrentPassengerIndex++
		if s.CurrentPassengerIndex < s.SeatsNeeded {
			return next(StepPassengerName)
		}
		return next(StepConfirm)

	case StepConfirm:
		if no(lower) {
			s.reset()
			return "Réservation annulée.\n\n" + welcomeMenu
		}
		if !yes(lower) {
			return again("❓ Répondez par *oui* ou *non*.")
		}
		if err := giveSeats(s); err != nil {
			return "❌ Réservation impossible : " + err.Error() + ". Tapez *menu* pour recommencer."
		}
		return next(StepPaymentMethodChoice)

	case StepPaymentMethodChoice:
		switch text {
		case "1":
			return bookWithCash(s, sender)
		case "2":
			s.PaymentMethod = "mobile"
			return next(StepCurrencyChoice)
		case "3":
			s.PaymentMethod = "card"
			return next(StepCurrencyChoice)
		}
		return again(badChoice)

	// ---- Online payment ----
	case StepCurrencyChoice:
		currency, ok := map[string]string{"1": "USD", "2": "CDF"}[text]
		if !ok {
			return again(badChoice)
		}
		s.Currency = currency
		if s.PaymentMethod == "card" {
			return next(StepPaymentProcessing)
		}
		return next(StepPhonePaymentChoice)

	case StepPhonePaymentChoice:
		switch text {
		case "1":
			if !congolesePhone(s.UserPhone) {
				s.Step = StepFlexPayPhoneInput
				return again("ℹ️ Votre numéro WhatsApp n'est pas un numéro Mobile Money congolais, ou WhatsApp ne nous le donne pas.")
			}
			s.PaymentPhone = s.UserPhone
			return next(StepPaymentProcessing)
		case "2":
			return next(StepFlexPayPhoneInput)
		}
		return again(badChoice)

	case StepFlexPayPhoneInput:
		number, ok := normalizePhone(text)
		if !ok || !congolesePhone(number) {
			return again(badPhone)
		}
		s.PaymentPhone = number
		return next(StepPaymentProcessing)

	case StepPaymentProcessing:
		if no(lower) {
			s.reset()
			return "Paiement annulé.\n\n" + welcomeMenu
		}
		if !yes(lower) {
			return again(badChoice)
		}
		return startPayment(s, sender)

	case StepPaymentFailed, StepPaymentExpired:
		switch text {
		case "1":
			s.HasRetried = true
			return next(StepPaymentProcessing)
		case "2":
			s.reset()
			return "Réservation annulée.\n\n" + welcomeMenu
		}
		return again(badChoice)

	// ---- Agency creation ----
	case StepAgencyName, StepAgencyManagerName, StepAgencyAddress:
		if !validName(text) {
			return again("❌ Réponse invalide.")
		}
		switch s.Step {
		case StepAgencyName:
			s.AgencyName = text
			return next(StepAgencyManagerName)
		case StepAgencyManagerName:
			s.ManagerName = text
			return next(StepAgencyAddress)
		}
		s.Address = text
		return next(StepAgencyContactPhone)

	case StepAgencyContactPhone:
		number, ok := normalizePhone(text)
		if !ok {
			return again(badPhone)
		}
		s.ContactPhone = number
		return next(StepAgencyConfirm)

	case StepAgencyConfirm:
		if no(lower) {
			s.reset()
			return "Création d'agence annulée.\n\n" + welcomeMenu
		}
		if !yes(lower) {
			return again("❓ Répondez par *oui* ou *non*.")
		}
		id, _, _, err := createAgency(s.AgencyName, s.ManagerName, s.Address, s.ContactPhone)
		if err != nil {
			log.Printf("[ERROR] Demande d'agence : %v", err)
			return "❌ La demande n'a pas pu être enregistrée. Tapez *oui* pour réessayer ou *menu* pour annuler."
		}
		done := fmt.Sprintf("✅ *Demande d'agence enregistrée !*\n\n🏢 *Nom* : %s\n👔 *Responsable* : %s\n📍 *Adresse* : %s\n📞 *Téléphone* : %s\n🆔 *Demande* : %s\n\n⏳ Un administrateur doit maintenant la valider. L'agence recevra alors son adresse email de connexion et son mot de passe sur le numéro indiqué.\n\nTapez *menu* pour revenir au menu principal.", s.AgencyName, s.ManagerName, s.Address, s.ContactPhone, id)
		s.reset()
		return done

	case StepPasswordChangeMenu:
		switch text {
		case "1":
			s.reset()
			return "🔑 Connectez-vous avec l'email et le mot de passe reçus ici :\n" + AppURL + "\n\nPuis ouvrez *Paramètres* → *Changer le mot de passe*. N'envoyez jamais votre nouveau mot de passe sur WhatsApp."
		case "2":
			s.reset()
			return "D'accord. Vous pourrez le changer plus tard dans *Paramètres* sur le site.\n\nTapez *menu* pour revenir au menu principal."
		}
		return again(badChoice)

	// ---- Tickets and controllers ----
	case StepVerificationMenu:
		switch text {
		case "1":
			tickets, err := GetMyTickets(sender, s.UserPhone)
			if err != nil {
				log.Printf("[ERROR] Billets illisibles : %v", err)
				return again("❌ Vos billets sont indisponibles pour le moment.")
			}
			if len(tickets) == 0 {
				return again("ℹ️ Aucun billet à venir trouvé pour votre numéro WhatsApp.")
			}
			s.Tickets = tickets
			return next(StepSelectTicketDetails)
		case "2":
			return next(StepControllerEnterPin)
		}
		return again(badChoice)

	case StepSelectTicketDetails:
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > len(s.Tickets) {
			return again(badChoice)
		}
		ticket, err := GetTicketDetailsByID(s.Tickets[n-1].ID)
		if err != nil {
			log.Printf("[ERROR] Billet illisible : %v", err)
			return again("❌ Ce billet est indisponible pour le moment.")
		}
		if ticket.Status == "active" && ticket.BookingStatus != "cancelled" && ticket.BookingStatus != "refunded" {
			sendTicketCard(sender, ticket.BookingReference, ticketJourney(ticket), *ticket)
		}
		return formatTicketDetail(ticket) + navigation

	case StepControllerEnterPin:
		return enterControllerPIN(s, sender, text)

	case StepControllerSearch, StepControllerResults, StepControllerBooking:
		return processController(s, text)
	}

	log.Printf("[ERROR] Étape inconnue : %s", s.Step)
	s.reset()
	return welcomeMenu
}

// chooseFromPages reads an answer to a numbered list shown page by page. It returns the
// page to show, and the chosen index or -1 when only the page changes.
func chooseFromPages(answer string, page, total int) (int, int, string) {
	switch answer {
	case "01", "suivant":
		if (page+1)*pageSize >= total {
			return page, -1, "Vous êtes déjà sur la dernière page."
		}
		return page + 1, -1, ""
	case "00", "précédent", "precedent":
		if page == 0 {
			return page, -1, "Vous êtes déjà sur la première page."
		}
		return page - 1, -1, ""
	}
	n, err := strconv.Atoi(answer)
	if err != nil || n < 1 || n > total {
		return page, -1, fmt.Sprintf("❌ Choix invalide. Tapez un numéro entre 1 et %d.", total)
	}
	return page, n - 1, ""
}

// listJourneys shows the journeys of a date, or the nearest ones when there are none.
func listJourneys(s *Session, date string) string {
	resultsStep := StepSearchResults
	if s.Step == StepAgencyDateChoice || s.Step == StepAgencyDateInput {
		resultsStep = StepAgencyVoyages
	}

	results, err := SearchJourneys(s.Origin, s.Destination, date, s.FilterAgencyID, 100)
	notice := ""
	if err == nil && len(results) == 0 {
		notice = "ℹ️ Aucun voyage trouvé"
		if s.Origin != "" {
			notice += fmt.Sprintf(" pour %s → %s", s.Origin, s.Destination)
		}
		notice += " le " + formatDate(date) + "."
		results, err = SearchJourneys(s.Origin, s.Destination, "", s.FilterAgencyID, 5)
		if err == nil && s.Origin != "" {
			var others []JourneyResult
			others, err = SearchJourneys("", "", date, s.FilterAgencyID, 5) // other routes, same date
			results = append(results, others...)
		}
	}
	if err != nil {
		log.Printf("[ERROR] Recherche de voyages : %v", err)
		return "❌ La recherche est indisponible pour le moment.\n\n" + getPromptForStep(s)
	}
	if len(results) == 0 {
		return notice + "\n\n" + getPromptForStep(s)
	}

	s.Date, s.Results, s.VoyagePage, s.Step = date, results, 0, resultsStep
	if notice != "" {
		return notice + "\nVoici d'autres voyages :\n\n" + getPromptForStep(s)
	}
	return getPromptForStep(s)
}

// giveSeats checks that the journey can still be sold and numbers the passengers' seats.
func giveSeats(s *Session) error {
	if s.SelectedJourney.VehicleType == "bateau" {
		class, err := models.JourneyClass(DB, s.SelectedJourneyID, s.SelectedClassID)
		if err != nil || len(class.FreeSeats) < len(s.Passengers) {
			return fmt.Errorf("il n'y a plus assez de places dans cette classe")
		}
		for i := range s.Passengers {
			s.Passengers[i].SeatNumber = class.FreeSeats[i]
		}
	}
	if err := checkSeatsAvailable(s.SelectedJourneyID, s.SelectedClassID, len(s.Passengers)); err != nil {
		return err
	}
	if s.SelectedJourney.VehicleType != "bateau" {
		booked, err := GetBookedSeats(s.SelectedJourneyID)
		if err != nil {
			log.Printf("[ERROR] Sièges illisibles : %v", err)
			return fmt.Errorf("impossible de vérifier les places disponibles")
		}
		assignSeats(s.Passengers, booked)
	}
	return nil
}

func bookWithCash(s *Session, sender types.JID) string {
	if err := checkSeatsAvailable(s.SelectedJourneyID, s.SelectedClassID, len(s.Passengers)); err != nil {
		return "❌ Réservation impossible : " + err.Error() + ". Tapez *menu* pour recommencer."
	}
	tickets, ref, err := CreateGuestBookingWithClass(s.SelectedJourneyID, s.Passengers[0].Name, guestEmail(s.UserPhone), s.Passengers, "cash", s.SelectedClassID)
	if err != nil {
		log.Printf("[ERROR] Réservation en espèces : %v", err)
		return "❌ La réservation n'a pas pu être enregistrée.\n\n" + getPromptForStep(s)
	}

	total := 0.0
	for _, t := range tickets {
		t.BookingStatus = "pending"
		sendTicketCard(sender, ref, s.SelectedJourney, t)
		total += t.Price
	}
	s.reset()
	return fmt.Sprintf("✅ *Réservation enregistrée !*\n\n📌 Référence : *%s*\n💰 À payer au guichet avant le départ : %s\n\n🎫 Votre billet sera valable une fois payé. Présentez-le à l'embarquement.\n💡 Les passagers qui paient par Mobile Money ou par carte sont prioritaires sur les places disponibles.\n\nTapez *menu* pour revenir au menu principal.", ref, formatPrice(total))
}

func startPayment(s *Session, sender types.JID) string {
	fail := func(reason string) string {
		if s.HasRetried {
			s.reset()
			return "❌ " + reason + "\n\nLa réservation est annulée. Tapez *menu* pour recommencer."
		}
		s.Step, s.PaymentError = StepPaymentFailed, "❌ "+reason
		return getPromptForStep(s)
	}

	if err := checkSeatsAvailable(s.SelectedJourneyID, s.SelectedClassID, len(s.Passengers)); err != nil {
		return "❌ Réservation impossible : " + err.Error() + ". Tapez *menu* pour recommencer."
	}

	var url, reference string
	var err error
	if s.PaymentMethod == "card" {
		url, reference, err = InitiateOnlinePayment(s.SelectedJourneyID, s.SelectedJourney, s.Passengers, s.UserPhone, s.Currency, sender.String(), "", s.SelectedClassID)
		if err == nil && url == "" {
			err = fmt.Errorf("FlexPay n'a pas donné de page de paiement pour %s", reference)
		}
	} else {
		_, reference, err = InitiateMobileMoneyPayment(s.SelectedJourneyID, s.SelectedJourney, s.Passengers, s.PaymentPhone, s.UserPhone, s.Currency, sender.String(), s.SelectedClassID)
	}
	if err != nil {
		log.Printf("[ERROR] Lancement du paiement : %v", err)
		return fail("Le paiement n'a pas pu être lancé.")
	}

	s.OrderNumber, s.PaymentURL, s.Step = reference, url, StepPaymentCompleted
	return getPromptForStep(s)
}

// guestEmail marks the bookings made from a WhatsApp number, to find them again later.
func guestEmail(phone string) string {
	return fmt.Sprintf("whatsapp+%s@ayaletrans.local", phone)
}

// ======================== SENDING ========================

// deliver and uploadImage are the only two calls that send something to WhatsApp.
var deliver = func(to types.JID, msg *waE2E.Message) error {
	if Client == nil {
		return fmt.Errorf("WhatsApp non connecté")
	}
	_, err := Client.SendMessage(context.Background(), to, msg)
	return err
}

var uploadImage = func(data []byte) (whatsmeow.UploadResponse, error) {
	if Client == nil {
		return whatsmeow.UploadResponse{}, fmt.Errorf("WhatsApp non connecté")
	}
	return Client.Upload(context.Background(), data, whatsmeow.MediaImage)
}

func SendText(to types.JID, text string) {
	if text == "" {
		return
	}
	// Numbers typed on the website can start with + or 0, WhatsApp addresses never do
	if to.Server == types.DefaultUserServer && (strings.HasPrefix(to.User, "+") || strings.HasPrefix(to.User, "0")) {
		to.User = CleanPhoneNumber(to.User)
	}
	// Never log the text itself: welcome messages contain the PIN
	log.Printf("[INFO] Sending WhatsApp message to %s (%d characters)", to, len(text))
	if err := deliver(to, &waE2E.Message{Conversation: proto.String(text)}); err != nil {
		log.Printf("[ERROR] Failed to send WhatsApp message to %s: %v", to, err)
	}
}

// sendTicketCard sends the ticket as a picture, or as a text when that fails.
func sendTicketCard(to types.JID, ref string, j JourneyResult, t CreatedTicket) {
	err := func() error {
		status := "Payé"
		if t.BookingStatus == "pending" {
			status = "À payer"
		} else if t.PaymentMethod == "" {
			status = "Réservé"
		}
		img, err := renderTicketCard(
			j.AgencyName, ref, j.Origin, j.Destination, formatDate(j.Date), formatTime(j.Time), formatTime(j.ArrivalTime),
			t.PassengerName, t.PassengerPhone, t.SeatNumber, t.Price, status,
			j.BusRegistration, j.AgencyPhone, t.QRToken,
		)
		if err != nil {
			return err
		}
		uploaded, err := uploadImage(img)
		if err != nil {
			return err
		}
		return deliver(to, &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL:           proto.String(uploaded.URL),
			DirectPath:    proto.String(uploaded.DirectPath),
			MediaKey:      uploaded.MediaKey,
			Mimetype:      proto.String("image/png"),
			FileEncSHA256: uploaded.FileEncSHA256,
			FileSHA256:    uploaded.FileSHA256,
			FileLength:    proto.Uint64(uploaded.FileLength),
			Caption:       proto.String(fmt.Sprintf("🎫 %s — %s — Siège %s", ref, t.PassengerName, t.SeatNumber)),
		}})
	}()
	if err != nil {
		log.Printf("[ERROR] Image du billet %s non envoyée : %v", ref, err)
		SendText(to, fmt.Sprintf("🎫 *Billet %s*\n👤 %s\n🧭 %s → %s\n📅 %s\n💺 Siège %s\n\nL'image du billet n'a pas pu être envoyée : présentez cette référence à l'embarquement.",
			ref, t.PassengerName, j.Origin, j.Destination, formatDateTime(j.Date, j.Time), t.SeatNumber))
	}
}

// ======================== FORMATTING ========================

func formatDate(date string) string {
	if d, err := time.Parse("2006-01-02", date[:min(len(date), 10)]); err == nil {
		return d.Format("02/01/2006")
	}
	return date
}

func formatTime(clock string) string {
	parts := strings.Split(clock, ":")
	if len(parts) < 2 {
		return clock
	}
	return fmt.Sprintf("%02sh%02s", parts[0], parts[1])
}

func formatDateTime(date, clock string) string {
	if date == "" || clock == "" {
		return formatDate(date) + formatTime(clock)
	}
	return formatDate(date) + " à " + formatTime(clock)
}

func journeyDuration(r JourneyResult) string {
	parse := func(date, clock string) (time.Time, error) {
		return time.Parse("2006-01-02 15:04", date[:min(len(date), 10)]+" "+clock[:min(len(clock), 5)])
	}
	start, err1 := parse(r.Date, r.Time)
	end, err2 := parse(r.ArrivalDate, r.ArrivalTime)
	if err1 != nil || err2 != nil || !end.After(start) {
		return ""
	}
	minutes := int(end.Sub(start).Minutes())
	return fmt.Sprintf("%dh%02d", minutes/60, minutes%60)
}

var digitEmojis = []string{"0️⃣", "1️⃣", "2️⃣", "3️⃣", "4️⃣", "5️⃣", "6️⃣", "7️⃣", "8️⃣", "9️⃣"}

const pageSize = 10

func numberEmoji(n int) string {
	if n == 10 {
		return "🔟"
	}
	var b strings.Builder
	for _, c := range strconv.Itoa(n) {
		b.WriteString(digitEmojis[c-'0'])
	}
	return b.String()
}

// formatPages shows one page of a numbered list. Numbers continue from page to page.
func formatPages(title string, page, total int, item func(i int) string) string {
	end := min((page+1)*pageSize, total)
	var b strings.Builder
	b.WriteString(title)
	if total > pageSize {
		b.WriteString(fmt.Sprintf(" (page %d/%d)", page+1, (total+pageSize-1)/pageSize))
	}
	b.WriteString(" :\n\n")
	for i := page * pageSize; i < end; i++ {
		b.WriteString(numberEmoji(i+1) + " " + item(i) + "\n")
	}
	if page > 0 {
		b.WriteString("\n⬅️ Page précédente : tapez 00")
	}
	if end < total {
		b.WriteString("\n➡️ Page suivante : tapez 01")
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatAgencyList(s *Session) string {
	return formatPages("🏢 *Agences actives*", s.AgencyPage, len(s.Agencies), func(i int) string { return s.Agencies[i].Name }) +
		"\n\nRépondez avec le numéro de l'agence choisie."
}

func formatPaginatedResults(s *Session) string {
	return formatPages("🚌 *Voyages disponibles*", s.VoyagePage, len(s.Results), func(i int) string {
		r := s.Results[i]
		line := fmt.Sprintf("%s → %s\n• Agence : %s\n• 🚀 Départ : %s\n", r.Origin, r.Destination, r.AgencyName, formatDateTime(r.Date, r.Time))
		if arrival := formatDateTime(r.ArrivalDate, r.ArrivalTime); arrival != "" {
			line += "• 🏁 Arrivée : " + arrival + "\n"
		}
		if duration := journeyDuration(r); duration != "" {
			line += "• ⏱️ Durée estimée : " + duration + "\n"
		}
		return line + "• 💰 Prix : " + journeyPriceLabel(r) + "\n"
	}) + "\n\nTapez le numéro du voyage choisi."
}

func formatClassChoice(classes []ClassInfo) string {
	var b strings.Builder
	b.WriteString("🚤 *Choisissez une classe pour ce bateau* :\n\n")
	for i, c := range classes {
		b.WriteString(fmt.Sprintf("%s %s\n• 💰 Prix : %s\n• 💺 Places disponibles : %d\n\n",
			numberEmoji(i+1), c.Name, formatPrice(c.Price), c.AvailableSeats))
	}
	b.WriteString("Tapez le numéro de la classe choisie.")
	return b.String()
}

func buildConfirmSummary(s *Session) string {
	j := s.SelectedJourney
	var b strings.Builder
	b.WriteString(fmt.Sprintf("📋 *Récapitulatif*\n\n🧭 %s → %s\n🏢 %s\n📅 Départ : %s\n", j.Origin, j.Destination, j.AgencyName, formatDateTime(j.Date, j.Time)))
	for _, c := range j.Classes {
		if c.ID == s.SelectedClassID {
			b.WriteString("🎟️ Classe : " + c.Name + "\n")
		}
	}
	b.WriteString("\n👥 Passager(s) :\n")
	for _, p := range s.Passengers {
		b.WriteString(fmt.Sprintf("- %s (%s)\n", p.Name, valueOr(p.Phone, "sans téléphone")))
	}
	b.WriteString(fmt.Sprintf("\n💰 Montant total : %s\n\n✅ Confirmez-vous la réservation ? (oui/non)", formatPrice(j.Price*float64(len(s.Passengers)))))
	return b.String()
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// ======================== READING ANSWERS ========================

func validName(text string) bool {
	letters := 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters >= 2 && len([]rune(text)) <= 100
}

// normalizePhone reads a number typed by a customer: 0974000000, +243 974 000 000 or a
// foreign number with its country code.
func normalizePhone(text string) (string, bool) {
	if !phoneInput.MatchString(text) {
		return "", false
	}
	number := CleanPhoneNumber(text)
	if strings.HasPrefix(number, "243") {
		return number, len(number) == 12
	}
	return number, len(number) >= 11 && len(number) <= 15
}

func congolesePhone(number string) bool {
	return strings.HasPrefix(number, "243") && len(number) == 12
}

// parseDate returns a date typed by a customer as YYYY-MM-DD, or "" if it does not exist.
func parseDate(input string) string {
	fields := strings.FieldsFunc(strings.ToLower(input), func(r rune) bool { return strings.ContainsRune("/-. ", r) })
	if len(fields) != 3 {
		return ""
	}
	month, ok := frenchMonths[fields[1]]
	if !ok {
		month, _ = strconv.Atoi(fields[1])
	}
	day, _ := strconv.Atoi(strings.TrimSuffix(fields[0], "er"))
	year, _ := strconv.Atoi(fields[2])
	date := fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return ""
	}
	return date
}

var frenchMonths = map[string]int{
	"janvier": 1, "février": 2, "fevrier": 2, "mars": 3, "avril": 4,
	"mai": 5, "juin": 6, "juillet": 7, "août": 8, "aout": 8,
	"septembre": 9, "octobre": 10, "novembre": 11, "décembre": 12, "decembre": 12,
}

func getActiveAgencies() ([]Agency, error) {
	var agencies []Agency
	err := DB.Select(&agencies, `
		SELECT o.id, o.name FROM organizations o
		WHERE o.is_active AND EXISTS (SELECT 1 FROM journeys j
			WHERE j.organization_id = o.id AND j.status IN ('scheduled', 'boarding')
			  AND j.departure_date + j.departure_time > $1::timestamp)
		ORDER BY RANDOM()`, localNow())
	if err != nil {
		return nil, err
	}
	return agencies, nil
}

func assignSeats(passengers []PassengerDraft, bookedSeats []string) {
	taken := map[string]bool{}
	for _, s := range bookedSeats {
		taken[s] = true
	}
	seatNum := 1
	for i := range passengers {
		for {
			candidate := fmt.Sprintf("%d", seatNum)
			if !taken[candidate] {
				passengers[i].SeatNumber = candidate
				taken[candidate] = true
				seatNum++
				break
			}
			seatNum++
		}
	}
}

// createAgency creates a pending agency request in the database
// Returns the pending agency ID, manager email, and default password on success
func createAgency(name, managerName, address, contactPhone string) (string, string, string, error) {
	var pendingAgencyID string

	// Generate email from agency name: lowercase, remove spaces/special chars, add domain
	// Example: "KANZANZA SAFARI" -> "kanzanzasafari@ayaletrans.com"
	cleanName := strings.ToLower(name)
	cleanName = strings.ReplaceAll(cleanName, " ", "")
	// Remove any non-alphanumeric characters (keep only a-z, 0-9)
	var emailName strings.Builder
	for _, r := range cleanName {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			emailName.WriteRune(r)
		}
	}
	email := fmt.Sprintf("%s@ayaletrans.com", emailName.String())

	// Add timestamp suffix to ensure uniqueness if needed
	// This handles the case where two agencies might have similar names
	email = fmt.Sprintf("%s%d", strings.TrimSuffix(email, "@ayaletrans.com"), time.Now().UnixNano()%10000) + "@ayaletrans.com"

	// Generate a default password (8 chars alphanumeric)
	defaultPassword := generateDefaultPassword(8)

	// Use a transaction to create pending agency atomically
	tx, err := DB.Beginx()
	if err != nil {
		return "", "", "", fmt.Errorf("échec du début de transaction : %w", err)
	}
	defer tx.Rollback()

	// Create pending agency request
	err = tx.QueryRow(`
		INSERT INTO pending_agencies (id, agency_name, manager_name, address, contact_phone, email, default_password, status, created_at, updated_at)
		VALUES (uuid_generate_v4(), $1, $2, $3, $4, $5, $6, 'pending', NOW(), NOW())
		RETURNING id
	`, name, managerName, address, contactPhone, email, defaultPassword).Scan(&pendingAgencyID)

	if err != nil {
		return "", "", "", fmt.Errorf("échec de la création de la demande d'agence : %w", err)
	}

	// Commit transaction
	if err = tx.Commit(); err != nil {
		return "", "", "", fmt.Errorf("échec de la validation de la transaction : %w", err)
	}

	return pendingAgencyID, email, defaultPassword, nil
}

// generateDefaultPassword generates a random alphanumeric password of given length
func generateDefaultPassword(length int) string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	for i := range b {
		// Use crypto/rand for secure random generation
		randomByte := make([]byte, 1)
		if _, err := rand.Read(randomByte); err != nil {
			// Fallback to time-based if crypto/rand fails
			b[i] = charset[time.Now().UnixNano()%int64(len(charset))]
		} else {
			b[i] = charset[int(randomByte[0])%len(charset)]
		}
	}
	return string(b)
}
