package whatsapp

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"
	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

var Client *whatsmeow.Client
var currentQR []byte
var qrMutex sync.RWMutex
var InitError error

func GetCurrentQR() []byte {
	qrMutex.RLock()
	defer qrMutex.RUnlock()
	return currentQR
}

// setCurrentQR sets the QR code to scan, or none.
func setCurrentQR(code string) {
	if code == "" {
		qrMutex.Lock()
		currentQR = nil
		qrMutex.Unlock()
		return
	}
	png, err := qrcode.Encode(code, qrcode.Medium, 400)
	if err != nil {
		log.Printf("[WHATSAPP-INIT] ❌ Failed to encode QR code to PNG: %v", err)
		return
	}
	qrMutex.Lock()
	currentQR = png
	qrMutex.Unlock()
	log.Printf("[WHATSAPP-INIT] ✓ QR code PNG stored successfully (%d bytes)", len(png))
}

// renderQRCodeTerminal renders a QR code as ASCII/ANSI in the terminal
func renderQRCodeTerminal(code string) string {
	// For terminal display, we'll output the raw code and a link to view it
	// since rendering ASCII QR from PNG in pure Go is complex
	return fmt.Sprintf(`
╔═══════════════════════════════════════════════════════════════╗
║                    WHATSAPP QR CODE                          ║
╠═══════════════════════════════════════════════════════════════╣
║  Scan this QR code with WhatsApp on your phone:             ║
║                                                              ║
║  1. Open WhatsApp → Settings → Linked Devices               ║
║  2. Tap "Link a Device"                                     ║
║  3. Scan the QR code displayed at:                          ║
║                                                              ║
║     👉 http://localhost:3000/api/whatsapp/qr  (local)       ║
║     👉 https://your-domain.com/api/whatsapp/qr  (production)║
║                                                              ║
║  Raw QR Code Data:                                           ║
║  %s
║                                                              ║
║  The code will also be available at /api/whatsapp/qr        ║
╚═══════════════════════════════════════════════════════════════╝
`, strings.ReplaceAll(code, "\n", "\n║  "))
}

// container holds the WhatsApp sessions, in the application's database.
var container *sqlstore.Container

const pairingRetryDelay = 5 * time.Second

// Connect takes up the saved WhatsApp session, so that a restart needs no new QR code.
// Without one, it shows QR codes until a phone is linked.
func Connect(databaseURL string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic in Connect: %v", r)
		}
		InitError = err
	}()

	dbURL := addPgBouncerParams(databaseURL)
	log.Printf("[WHATSAPP-INIT] Connecting to database: %s", maskDatabaseURL(dbURL))
	container, err = sqlstore.New(context.Background(), "postgres", dbURL, waLog.Stdout("Database", "INFO", true))
	if err != nil {
		return fmt.Errorf("sqlstore.New failed: %w", err)
	}

	devices, err := container.GetAllDevices(context.Background())
	if err != nil {
		return fmt.Errorf("saved WhatsApp sessions are unreadable: %w", err)
	}
	device := chooseDevice(devices)
	if device == nil {
		go pair()
		return nil
	}

	log.Printf("[WHATSAPP-INIT] Saved session found, reconnecting as %s", device.ID)
	client := newClient(device)
	client.InitialAutoReconnect = true // the network may not be ready yet
	if err := client.Connect(); err != nil {
		return fmt.Errorf("reconnection failed: %w", err)
	}
	return nil
}

// chooseDevice returns the session to take up, or nil when a phone must be linked.
// Versions that paired at every start left one session for each: WhatsApp numbers them
// upwards, so the last one is the highest. Between several phone numbers nothing tells
// which one is in use, so the choice is left to the next pairing.
func chooseDevice(devices []*store.Device) *store.Device {
	var last *store.Device
	for _, device := range devices {
		if device.ID == nil {
			continue
		}
		if last != nil && device.ID.User != last.ID.User {
			log.Printf("[WHATSAPP-INIT] ⚠️ Sessions of several phone numbers are saved: scan the QR code with the right one")
			return nil
		}
		if last == nil || device.ID.Device > last.ID.Device {
			last = device
		}
	}
	return last
}

func newClient(device *store.Device) *whatsmeow.Client {
	client := whatsmeow.NewClient(device, waLog.Stdout("Client", "INFO", true))
	Client = client
	RegisterHandlers()
	registerConnectionStateHandlers(client)
	return client
}

// pair shows QR codes until a phone is linked.
func pair() {
	for !pairOnce() {
		time.Sleep(pairingRetryDelay)
	}
}

func pairOnce() (linked bool) {
	defer setCurrentQR("")
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[WHATSAPP-INIT] ❌ PANIC while pairing: %v", r)
		}
	}()

	client := newClient(container.NewDevice())
	codes, err := client.GetQRChannel(context.Background())
	if err == nil {
		err = client.Connect()
	}
	if err != nil {
		log.Printf("[WHATSAPP-INIT] ❌ Pairing could not start: %v", err)
		InitError = fmt.Errorf("pairing could not start: %w", err)
		return false
	}
	InitError = nil

	for evt := range codes {
		switch evt.Event {
		case whatsmeow.QRChannelEventCode:
			log.Printf("[WHATSAPP-INIT] 📱 New QR code: open /api/whatsapp/qr to scan it")
			log.Print(renderQRCodeTerminal(evt.Code))
			setCurrentQR(evt.Code)
		case whatsmeow.QRChannelSuccess.Event:
			log.Printf("[WHATSAPP-INIT] ✅ WhatsApp linked as %s", client.Store.ID)
			forgetOtherDevices(*client.Store.ID)
			return true
		default:
			log.Printf("[WHATSAPP-INIT] Pairing ended (%s), new QR code in a moment", evt.Event)
		}
	}
	client.Disconnect()
	return false
}

// forgetOtherDevices removes the sessions replaced by a new pairing, so that the next
// start takes up the right one.
func forgetOtherDevices(current types.JID) {
	devices, err := container.GetAllDevices(context.Background())
	if err != nil {
		log.Printf("[WHATSAPP-INIT] ⚠️ Old sessions unreadable: %v", err)
		return
	}
	for _, device := range devices {
		if device.ID == nil || *device.ID == current {
			continue
		}
		if err := container.DeleteDevice(context.Background(), device); err != nil {
			log.Printf("[WHATSAPP-INIT] ⚠️ Old session %s not removed: %v", device.ID, err)
		}
	}
}

// maskDatabaseURL masks the password in database URL for logging
func maskDatabaseURL(url string) string {
	// Simple masking: replace password part with ***
	if idx := strings.Index(url, "://"); idx != -1 {
		rest := url[idx+3:]
		if atIdx := strings.Index(rest, "@"); atIdx != -1 {
			userPass := rest[:atIdx]
			if colonIdx := strings.Index(userPass, ":"); colonIdx != -1 {
				return url[:idx+3] + userPass[:colonIdx+1] + "***" + rest[atIdx:]
			}
		}
	}
	return url
}

// addPgBouncerParams adds PgBouncer/Neon-compatible parameters to the PostgreSQL connection string
// to prevent "unnamed prepared statement does not exist" errors with lib/pq driver
// All three parameters are required for Neon/PgBouncer compatibility:
// - prefer_simple_protocol=true: forces simple protocol (no prepared statements)
// - statement_cache_mode=disable: disables statement caching to prevent 08P01 errors
// - binary_parameters=yes: uses binary parameter encoding to prevent parameter count mismatches
func addPgBouncerParams(dbURL string) string {
	// Only add for pooled connections
	isPooled := strings.Contains(dbURL, "neon.tech") ||
		strings.Contains(dbURL, "pgbouncer") ||
		strings.Contains(dbURL, "pooler")

	if !isPooled {
		return dbURL
	}

	// Check if already has query parameters
	hasQuery := strings.Contains(dbURL, "?")

	// Add all three required parameters for Neon/PgBouncer compatibility
	params := "prefer_simple_protocol=true&statement_cache_mode=disable&binary_parameters=yes"

	if hasQuery {
		// Check if parameters already exist
		if strings.Contains(dbURL, "prefer_simple_protocol=") &&
			strings.Contains(dbURL, "statement_cache_mode=") &&
			strings.Contains(dbURL, "binary_parameters=") {
			return dbURL
		}
		return dbURL + "&" + params
	}
	return dbURL + "?" + params
}

// registerConnectionStateHandlers logs the connection changes, and starts a new pairing
// when the phone unlinks the bot.
func registerConnectionStateHandlers(client *whatsmeow.Client) {
	client.AddEventHandler(func(evt interface{}) {
		switch v := evt.(type) {
		case *events.Connected:
			log.Printf("[WHATSAPP-CONNECTION] ✅ CONNECTED")
		case *events.Disconnected:
			log.Printf("[WHATSAPP-CONNECTION] ❌ DISCONNECTED: Websocket closed by server")
		case *events.ConnectFailure:
			log.Printf("[WHATSAPP-CONNECTION] ❌ CONNECT FAILURE: Reason=%v, Message=%s", v.Reason, v.Message)
		case *events.StreamReplaced:
			log.Printf("[WHATSAPP-CONNECTION] ❌ REPLACED: this session was opened by another server")
		case *events.LoggedOut:
			log.Printf("[WHATSAPP-CONNECTION] 🚪 LOGGED OUT: OnConnect=%v, Reason=%v. A new QR code must be scanned", v.OnConnect, v.Reason)
			go pair()
		}
	})
}
