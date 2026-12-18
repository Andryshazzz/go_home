package notification

import (
	"errors"
	"go_home/internal/httpresponse"
	httpmiddleware "go_home/internal/middleware"
	apperrors "go_home/pkg/errors"
	"go_home/pkg/jwt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type AccessParser interface {
	ParseAccess(token string) (*jwt.Claims, error)
}

type Handler struct {
	hub    *Hub
	tokens AccessParser
}

func NewHandler(hub *Hub, tokens AccessParser) *Handler {
	return &Handler{hub: hub, tokens: tokens}
}

func (h *Handler) RegisterRoutes(router gin.IRoutes, serviceAuth gin.HandlerFunc) {
	router.GET("/ws", h.Connect)
	router.POST("/internal/notify", serviceAuth, h.Notify)
}

func (h *Handler) Connect(c *gin.Context) {
	token := bearerToken(c.GetHeader("Authorization"))
	if token == "" {
		token = c.Query("token")
	}

	if token == "" {
		httpmiddleware.LoggerFromGin(c).Warn("missing websocket token")
		httpresponse.AbortWithError(c, apperrors.ErrInvalidToken)

		return
	}

	claims, err := h.tokens.ParseAccess(token)
	if err != nil || claims.Subject == "" {
		httpmiddleware.LoggerFromGin(c).Warn("invalid websocket token", zap.Error(err))
		httpresponse.AbortWithError(c, apperrors.ErrInvalidToken)

		return
	}

	if err := h.hub.Serve(c.Writer, c.Request, claims.Subject); err != nil && !errors.Is(err, ErrHubClosed) {
		httpmiddleware.LoggerFromGin(c).Warn("websocket serve failed", zap.Error(err))
	}
}

func (h *Handler) Notify(c *gin.Context) {
	var req NotifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpresponse.BindError(c, err)

		return
	}

	delivered, err := h.hub.sendNotification(httpmiddleware.LoggerFromGin(c), req.UserID, NewNotificationEvent(req.Message))
	if err != nil {
		httpresponse.Error(c, err)

		return
	}

	c.JSON(http.StatusOK, NotifyResponse{Delivered: delivered})
}

func bearerToken(header string) string {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}

	return parts[1]
}
