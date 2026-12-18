package httpmiddleware

import (
	"crypto/sha256"
	"crypto/subtle"

	"go_home/internal/httpresponse"
	apperrors "go_home/pkg/errors"

	"github.com/gin-gonic/gin"
)

const ServiceTokenHeader = "X-Service-Token"

type ServiceAuth struct {
	tokenHash [sha256.Size]byte
}

func NewServiceAuth(token string) *ServiceAuth {
	return &ServiceAuth{tokenHash: sha256.Sum256([]byte(token))}
}

func (m *ServiceAuth) Handle() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader(ServiceTokenHeader)
		if token == "" {
			LoggerFromGin(c).Warn("missing service token")
			httpresponse.AbortWithError(c, apperrors.ErrInvalidToken)

			return
		}

		got := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(got[:], m.tokenHash[:]) != 1 {
			LoggerFromGin(c).Warn("invalid service token")
			httpresponse.AbortWithError(c, apperrors.ErrInvalidToken)

			return
		}

		c.Next()
	}
}
