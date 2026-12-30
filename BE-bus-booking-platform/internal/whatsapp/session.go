package whatsapp

import (
	"sync"
	"time"
)

type Step string

const (
	StepMenu Step = "menu"

	// Search and booking
	StepSearchOrigin        Step = "search_origin"
	StepSearchDestination   Step = "search_destination"
	StepSearchDateChoice    Step = "search_date_choice"
	StepSearchDate          Step = "search_date"
	StepSearchResults       Step = "search_results"
	StepClassChoice         Step = "class_choice" // boats only
	StepSeatsCount          Step = "seats_count"
	StepPassengerName       Step = "passenger_name"
	StepPassengerPhone      Step = "passenger_phone"
	StepConfirm             Step = "confirm"
	StepPaymentMethodChoice Step = "payment_method_choice"

	// Online payment
	StepCurrencyChoice     Step = "currency_choice"
	StepPhonePaymentChoice Step = "payment_phone_choice"
	StepFlexPayPhoneInput  Step = "flexpay_phone_input"
	StepPaymentProcessing  Step = "payment_processing" // amount shown, waiting for the customer's go
	StepPaymentCompleted   Step = "payment_completed"  // sent to FlexPay, waiting for its result
	StepPaymentFailed      Step = "payment_failed"
	StepPaymentExpired     Step = "payment_expired"

	// Search by agency
	StepAgencyChoice     Step = "agency_choice"
	StepAgencyMenu       Step = "agency_menu"
	StepAgencyDateChoice Step = "agency_date_choice"
	StepAgencyDateInput  Step = "agency_date_input"
	StepAgencyVoyages    Step = "agency_voyages"

	// Agency creation
	StepAgencyName         Step = "agency_name"
	StepAgencyManagerName  Step = "agency_manager_name"
	StepAgencyAddress      Step = "agency_address"
	StepAgencyContactPhone Step = "agency_contact_phone"
	StepAgencyConfirm      Step = "agency_confirm"
	StepPasswordChangeMenu Step = "password_change_menu" // set when an administrator approves an agency

	// Tickets and controllers
	StepVerificationMenu    Step = "verification_menu"
	StepSelectTicketDetails Step = "select_ticket_details"
	StepControllerEnterPin  Step = "controller_enter_pin"
	StepControllerSearch    Step = "controller_search"
	StepControllerResults   Step = "controller_results"
	StepControllerBooking   Step = "controller_booking"
)

// sessionTimeout is how long a conversation is kept. After that, a new message starts
// from the menu instead of being taken as the answer to a forgotten question.
const sessionTimeout = 30 * time.Minute

type Agency struct {
	ID   string
	Name string
}

type PassengerDraft struct {
	SeatNumber string
	Name       string
	Phone      string
}

type Session struct {
	Step         Step
	LastActivity time.Time
	UserPhone    string // the customer's real number when WhatsApp gives it

	// Search and booking
	Origin                string
	Destination           string
	Date                  string
	FilterAgencyID        string // search within one agency only
	Results               []JourneyResult
	VoyagePage            int  // 0-based
	ResultsStep           Step // the list the journey was chosen from
	SelectedJourneyID     string
	SelectedJourney       JourneyResult
	SelectedClassID       string // boats only
	SeatsNeeded           int
	Passengers            []PassengerDraft
	CurrentPassengerIndex int

	// Payment
	PaymentMethod string // "mobile" or "card"
	PaymentPhone  string // Mobile Money number
	Currency      string // "USD" or "CDF"
	OrderNumber   string // our reference of the payment in progress
	PaymentURL    string // card payment page
	PaymentError  string
	HasRetried    bool // only one retry is allowed

	// Agencies
	Agencies       []Agency
	AgencyPage     int // 0-based
	SelectedAgency Agency
	AgencyName     string
	ManagerName    string
	Address        string
	ContactPhone   string

	// Tickets and controllers
	Tickets             []CreatedTicket
	Controller          *controllerAgent // set once the PIN is accepted
	ControllerResults   []string         // booking IDs, in the order shown
	ControllerBookingID string
}

type ClassInfo struct {
	ID             string
	Name           string
	Price          float64
	AvailableSeats int
}

type JourneyResult struct {
	ID              string
	Origin          string
	Destination     string
	Date            string
	Time            string
	ArrivalDate     string
	ArrivalTime     string
	Price           float64
	AgencyName      string
	AgencyPhone     string
	BusRegistration string
	VehicleType     string
	Classes         []ClassInfo
}

var sessions = map[string]*Session{}
var sessionsMu sync.Mutex

func getSession(phone string) *Session {
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	s, ok := sessions[phone]
	if !ok {
		s = &Session{Step: StepMenu, UserPhone: phone}
		sessions[phone] = s
	}
	return s
}

// reset forgets the conversation. It changes the session in place: whoever holds it
// sees the same empty session as the next message.
func (s *Session) reset() {
	*s = Session{Step: StepMenu, UserPhone: s.UserPhone, LastActivity: s.LastActivity}
}

// SetSessionStep moves a customer to a step, from outside the conversation.
func SetSessionStep(phone string, step Step) {
	s := getSession(CleanPhoneNumber(phone))
	s.reset()
	s.LastActivity = time.Now()
	s.Step = step
}

// goBack moves to the previous question, undoing the answer given to it.
func (s *Session) goBack() {
	switch s.Step {
	case StepSearchOrigin:
		s.Step = StepMenu
		if s.FilterAgencyID != "" {
			s.Step = StepAgencyMenu
		}
	case StepSearchDestination:
		s.Step = StepSearchOrigin
	case StepSearchDateChoice:
		s.Step = StepSearchDestination
	case StepSearchDate, StepSearchResults:
		s.Step = StepSearchDateChoice

	case StepAgencyMenu:
		s.Step = StepAgencyChoice
	case StepAgencyDateChoice:
		s.Step = StepAgencyMenu
	case StepAgencyDateInput, StepAgencyVoyages:
		s.Step = StepAgencyDateChoice

	case StepClassChoice:
		s.Step = s.ResultsStep
	case StepSeatsCount:
		s.Step = s.ResultsStep
		if s.SelectedJourney.VehicleType == "bateau" {
			s.Step = StepClassChoice
		}
	case StepPassengerName:
		if s.CurrentPassengerIndex == 0 {
			s.Step = StepSeatsCount
		} else {
			s.CurrentPassengerIndex--
			s.Step = StepPassengerPhone
		}
	case StepPassengerPhone:
		s.Step = StepPassengerName
	case StepConfirm:
		s.CurrentPassengerIndex = s.SeatsNeeded - 1
		s.Step = StepPassengerPhone

	case StepPaymentMethodChoice:
		s.Step = StepConfirm
	case StepCurrencyChoice, StepPaymentFailed, StepPaymentExpired:
		s.Step = StepPaymentMethodChoice
	case StepPhonePaymentChoice:
		s.Step = StepCurrencyChoice
	case StepFlexPayPhoneInput:
		s.Step = StepPhonePaymentChoice
	case StepPaymentProcessing:
		s.Step = StepPhonePaymentChoice
		if s.PaymentMethod == "card" {
			s.Step = StepCurrencyChoice
		}

	case StepAgencyManagerName:
		s.Step = StepAgencyName
	case StepAgencyAddress:
		s.Step = StepAgencyManagerName
	case StepAgencyContactPhone:
		s.Step = StepAgencyAddress
	case StepAgencyConfirm:
		s.Step = StepAgencyContactPhone

	case StepSelectTicketDetails, StepControllerEnterPin:
		s.Step = StepVerificationMenu
	case StepControllerSearch:
		s.Controller = nil // leaving the counter asks for the PIN again
		s.Step = StepVerificationMenu
	case StepControllerResults, StepControllerBooking:
		s.Step = StepControllerSearch

	default:
		s.reset()
	}
}
