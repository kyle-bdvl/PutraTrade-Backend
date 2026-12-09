package putratrade

import (
	"net/http"

	"github.com/google/uuid"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/auth"
	"putra-trade/internal/store"
)

// authHandler serves the Phase 1 authentication endpoints.
type authHandler struct {
	auth authManager
}

// newAuthHandler returns a new auth handler wired to the auth manager.
func newAuthHandler(m authManager) authHandler {
	return authHandler{auth: m}
}

// registerRequest is the unexported Phase 1 registration DTO.
type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

// loginRequest is the unexported Phase 1 login DTO.
type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// userResponse is the unexported Phase 1 user DTO.
type userResponse struct {
	ID              uuid.UUID `json:"id"`
	Email           string    `json:"email"`
	DisplayName     string    `json:"display_name"`
	ExperienceLevel string    `json:"experience_level"`
	Role            string    `json:"role"`
}

// authResponse is the unexported Phase 1 auth response DTO: user data plus
// the JWT access token.
type authResponse struct {
	User  userResponse `json:"user"`
	Token string       `json:"token"`
}

// Register handles POST /api/v1/auth/register.
func (h authHandler) Register(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := request.Decode(r, &req); err != nil {
		failure.Respond(w, err)
		return
	}

	result, err := h.auth.Register(r.Context(), auth.RegisterInput{
		Email:       req.Email,
		Password:    req.Password,
		DisplayName: req.DisplayName,
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newAuthResponse(result))
}

// Login handles POST /api/v1/auth/login.
func (h authHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := request.Decode(r, &req); err != nil {
		failure.Respond(w, err)
		return
	}

	result, err := h.auth.Login(r.Context(), auth.LoginInput{
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newAuthResponse(result))
}

// Me handles GET /api/v1/auth/me.
func (h authHandler) Me(w http.ResponseWriter, r *http.Request) {
	userID := UserFrom(r.Context())
	user, err := h.auth.Me(r.Context(), userID)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newUserResponse(user))
}

// newAuthResponse converts an auth manager result into the auth response DTO.
func newAuthResponse(result auth.AuthResult) authResponse {
	return authResponse{
		User:  newUserResponse(result.User),
		Token: result.Token,
	}
}

// newUserResponse converts a store user into the user response DTO.
func newUserResponse(u store.User) userResponse {
	return userResponse{
		ID:              u.ID,
		Email:           u.Email,
		DisplayName:     u.DisplayName,
		ExperienceLevel: u.ExperienceLevel,
		Role:            u.Role,
	}
}
