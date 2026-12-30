package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/bus-booking/BE-bus-booking-platform/internal/whatsapp"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

type PaymentHandler struct {
	DB *sqlx.DB
}

func NewPaymentHandler(db *sqlx.DB) *PaymentHandler {
	return &PaymentHandler{DB: db}
}

type flexPayCallbackPayload struct {
	Code              string `json:"code"`
	Reference         string `json:"reference"`
	ProviderReference string `json:"provider_reference"`
	OrderNumber       string `json:"orderNumber"`
	Message           string `json:"message,omitempty"`
}

// FlexPayCallback reçoit la notification serveur-à-serveur envoyée par FlexPay
// (callback_url). Cette route est publique : son contenu sert seulement de signal, et
// SettlePayment demande le statut réel à FlexPay avant d'émettre un billet.
func (h *PaymentHandler) FlexPayCallback(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot read body"})
		return
	}

	var payload flexPayCallbackPayload
	if err := json.Unmarshal(body, &payload); err != nil || payload.OrderNumber == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload"})
		return
	}
	log.Printf("payment callback: order=%q code=%q reference=%q", payload.OrderNumber, payload.Code, payload.Reference)

	status, err := whatsapp.SettlePayment(payload.OrderNumber, whatsapp.SettlementHint{
		ProviderReference: payload.ProviderReference,
		RawCallback:       string(body),
		Message:           payload.Message,
	})
	if errors.Is(err, whatsapp.ErrPaymentNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown order"})
		return
	}
	if err != nil {
		// Not a success answer, so that FlexPay can send the notification again
		log.Printf("payment callback: order %q not settled: %v", payload.OrderNumber, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment could not be verified"})
		return
	}

	log.Printf("payment callback: order %q status %s", payload.OrderNumber, status)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// FlexPayApprove handles the redirect URL for approved payments
func (h *PaymentHandler) FlexPayApprove(c *gin.Context) {
	// This is just a visual redirect for the client
	// Payment status should be verified via the webhook (callback_url)
	c.JSON(http.StatusOK, gin.H{
		"status":  "approved",
		"message": "Payment approved. You will be redirected shortly.",
	})
}

// FlexPayCancel handles the redirect URL for cancelled payments
func (h *PaymentHandler) FlexPayCancel(c *gin.Context) {
	// This is just a visual redirect for the client
	// Payment status should be verified via the webhook (callback_url)
	c.JSON(http.StatusOK, gin.H{
		"status":  "cancelled",
		"message": "Payment cancelled. You will be redirected shortly.",
	})
}

// FlexPayDecline handles the redirect URL for declined payments
func (h *PaymentHandler) FlexPayDecline(c *gin.Context) {
	// This is just a visual redirect for the client
	// Payment status should be verified via the webhook (callback_url)
	c.JSON(http.StatusOK, gin.H{
		"status":  "declined",
		"message": "Payment declined. You will be redirected shortly.",
	})
}