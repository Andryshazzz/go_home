package transferhandler

import (
	"context"
	"net/http"

	"go_home/internal/domain/dto"
	"go_home/internal/domain/entity"
	"go_home/internal/domain/validation"
	"go_home/internal/endpoint/controller/http/httpresponse"
	httpmiddleware "go_home/internal/middleware"
	apperrors "go_home/pkg/errors"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type TransferService interface {
	Transfer(ctx context.Context, req entity.TransferRequest) (entity.TransferResult, error)
}

type TransferHTTPHandler struct {
	transferService TransferService
}

func NewTransferHTTPHandler(transferService TransferService) *TransferHTTPHandler {
	return &TransferHTTPHandler{transferService: transferService}
}

func (h *TransferHTTPHandler) RegisterRoutes(router *gin.RouterGroup) {
	router.POST("/transfers", h.transfer)
}

// transfer godoc
// @Summary      Transfer money
// @Description  Transfers money from the balance of the current user to the balance of another user. The amount is a string with up to 2 decimal places, e.g. "20.51".
// @Tags         transfers
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request  body      dto.TransferRequest  true  "Recipient and amount"
// @Success      200      {object}  dto.TransferResponse
// @Failure      400      {object}  dto.ErrorResponse
// @Failure      401      {object}  dto.ErrorResponse
// @Failure      404      {object}  dto.ErrorResponse
// @Failure      422      {object}  dto.ErrorResponse
// @Failure      500      {object}  dto.ErrorResponse
// @Router       /transfers [post]
func (h *TransferHTTPHandler) transfer(c *gin.Context) {
	fromID, ok := httpmiddleware.GetUserUUID(c)
	if !ok {
		httpresponse.Error(c, apperrors.ErrInvalidToken)
		return
	}

	var request dto.TransferRequest

	if err := c.ShouldBindJSON(&request); err != nil {
		httpresponse.BindError(c, err)
		return
	}

	toID, err := uuid.Parse(request.ToUserID)
	if err != nil {
		httpresponse.Error(c, apperrors.ErrInvalidArgument.WithDetails(
			apperrors.FieldError{Field: "to_user_id", Reason: "uuid"},
		))
		return
	}

	amount, err := validation.Amount(request.Amount)
	if err != nil {
		httpresponse.Error(c, err)
		return
	}

	result, err := h.transferService.Transfer(c.Request.Context(), entity.TransferRequest{
		FromUserID: fromID,
		ToUserID:   toID,
		Amount:     amount,
	})
	if err != nil {
		httpresponse.Error(c, err)
		return
	}

	c.JSON(http.StatusOK, dto.TransferResponse{
		ToUserID: toID.String(),
		Amount:   result.Amount.StringFixed(2),
		Balance:  result.Balance.StringFixed(2),
	})
}
