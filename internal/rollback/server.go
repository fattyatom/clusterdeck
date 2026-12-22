package rollback

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	authv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

// Callers lets one Kubernetes account in, by the token it sends.
type Callers struct {
	Core kubernetes.Interface
	// User is that account, like system:serviceaccount:clusterdeck:clusterdeck.
	User string
	// Audience must be in the token, so one meant for the Kubernetes API or
	// another service does not work here.
	Audience string
	Logger   *slog.Logger
}

var (
	errNoToken  = errors.New("a valid service account token is needed")
	errNotYou   = errors.New("this account may not ask for rollbacks")
	errNoReview = errors.New("the token could not be checked")
)

func (c *Callers) check(ctx context.Context, header string) error {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return errNoToken
	}
	review, err := c.Core.AuthenticationV1().TokenReviews().Create(ctx, &authv1.TokenReview{
		Spec: authv1.TokenReviewSpec{Token: token, Audiences: []string{c.Audience}},
	}, metav1.CreateOptions{})
	if err != nil {
		c.Logger.Error("token not reviewed", "error", err.Error())
		return errNoReview
	}
	if !review.Status.Authenticated || !slices.Contains(review.Status.Audiences, c.Audience) {
		return errNoToken
	}
	if c.User == "" || review.Status.User.Username != c.User {
		c.Logger.Warn("another account asked for a rollback", "account", review.Status.User.Username)
		return errNotYou
	}
	return nil
}

type Roller interface {
	RollBack(ctx context.Context, req Request) (*gitops.PullRequest, error)
}

// Handler serves the rollbacks of service to callers.
func Handler(callers *Callers, service Roller) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		switch err := callers.check(r.Context(), r.Header.Get("Authorization")); err {
		case nil:
		case errNoToken:
			writeJSON(w, http.StatusUnauthorized, failure{Error: err.Error()})
			return
		case errNotYou:
			writeJSON(w, http.StatusForbidden, failure{Error: err.Error()})
			return
		default:
			writeJSON(w, http.StatusBadGateway, failure{Error: err.Error()})
			return
		}
		var req Request
		body := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		body.DisallowUnknownFields()
		if err := body.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, failure{Error: "the request could not be read", Kind: "invalid"})
			return
		}
		pr, err := service.RollBack(r.Context(), req)
		if err != nil {
			status := http.StatusBadGateway
			if gitops.Refused(err) {
				status = http.StatusUnprocessableEntity
			}
			writeJSON(w, status, failure{Error: err.Error(), Kind: kindOf(err)})
			return
		}
		writeJSON(w, http.StatusOK, answer{Number: pr.Number, URL: pr.URL, Branch: pr.Branch, Existing: pr.Existing, Unmerged: pr.Unmerged})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
