package notification

type NotifyRequest struct {
	UserID  string `json:"user_id" binding:"required"       example:"11111111-1111-1111-1111-111111111111"`
	Message string `json:"message" binding:"required,max=1000" example:"Your balance was topped up"`
}

type NotifyResponse struct {
	Delivered int `json:"delivered"`
}
