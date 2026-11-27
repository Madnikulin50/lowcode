package rest

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/payload"
	"github.com/madnikulin50/lowcode/server/system/service"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// Vault — встроенное хранилище секретов (system/service/vault.go).
//
// Все ответы маскируют значение (secrets.Mask); открытое значение отдаёт
// только POST /vault/items/{itemID}/reveal — с записью в actionlog.
//
//	GET    /vault/items?kind=&query=&tags=&limit=
//	POST   /vault/items
//	GET    /vault/items/{itemID}
//	PUT    /vault/items/{itemID}
//	DELETE /vault/items/{itemID}
//	POST   /vault/items/{itemID}/reveal
//	GET    /vault/items/{itemID}/shares
//	PUT    /vault/items/{itemID}/shares           {userID|roleID, level}
//	DELETE /vault/items/{itemID}/shares/{shareID}
//	GET    /vault/items/{itemID}/versions
//	POST   /vault/items/{itemID}/versions/{versionID}/restore
//	POST   /vault/rotate-keys
//
// Hand-written (not in rest.yaml); the client methods are hand-written too.
type Vault struct{}

type (
	vaultItemPayload struct {
		VaultItemID uint64 `json:"vaultItemID,string"`
		OwnerID     uint64 `json:"ownerID,string"`
		Kind        string `json:"kind"`
		Name        string `json:"name"`
		Username    string `json:"username,omitempty"`
		Secret      string `json:"secret,omitempty"`
		URL         string `json:"url,omitempty"`
		Notes       string `json:"notes,omitempty"`
		Tags        string `json:"tags,omitempty"`
		CreatedAt   string `json:"createdAt,omitempty"`
		UpdatedAt   string `json:"updatedAt,omitempty"`
	}

	saveVaultItemRequest struct {
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Username string `json:"username,omitempty"`
		Secret   string `json:"secret,omitempty"`
		URL      string `json:"url,omitempty"`
		Notes    string `json:"notes,omitempty"`
		Tags     string `json:"tags,omitempty"`
	}

	vaultSharePayload struct {
		ShareID   uint64 `json:"shareID,string"`
		UserID    uint64 `json:"userID,string,omitempty"`
		RoleID    uint64 `json:"roleID,string,omitempty"`
		Level     string `json:"level"`
		CreatedAt string `json:"createdAt,omitempty"`
	}

	saveVaultShareRequest struct {
		UserID uint64 `json:"userID,string,omitempty"`
		RoleID uint64 `json:"roleID,string,omitempty"`
		Level  string `json:"level"`
	}

	vaultVersionPayload struct {
		VersionID uint64 `json:"versionID,string"`
		ItemID    uint64 `json:"itemID,string"`
		CreatedBy uint64 `json:"createdBy,string,omitempty"`
		CreatedAt string `json:"createdAt,omitempty"`
	}
)

func makeVaultItemPayload(i *types.VaultItem) vaultItemPayload {
	out := vaultItemPayload{
		VaultItemID: i.ID,
		OwnerID:     i.OwnerID,
		Kind:        i.Kind,
		Name:        i.Name,
		Username:    i.Username,
		Secret:      i.Secret,
		URL:         i.URL,
		Notes:       i.Notes,
		Tags:        i.Tags,
		CreatedAt:   i.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
	if i.UpdatedAt != nil {
		out.UpdatedAt = i.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	return out
}

func makeVaultSharePayload(s *types.VaultShare) vaultSharePayload {
	out := vaultSharePayload{
		ShareID:   s.ID,
		UserID:    s.UserID,
		RoleID:    s.RoleID,
		Level:     s.Level,
		CreatedAt: s.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
	return out
}

func makeVaultVersionPayload(v *types.VaultItemVersion) vaultVersionPayload {
	return vaultVersionPayload{
		VersionID: v.ID,
		ItemID:    v.ItemID,
		CreatedBy: v.CreatedBy,
		CreatedAt: v.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}

func (Vault) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	f := types.VaultItemFilter{
		Kind:  q.Get("kind"),
		Query: q.Get("query"),
		Tags:  q.Get("tags"),
	}
	if v := payload.ParseUint64(q.Get("limit")); v > 0 {
		f.Limit = uint(v)
	}

	set, f, err := service.DefaultVault.List(r.Context(), f)
	if err != nil {
		api.Send(w, r, err)
		return
	}

	out := make([]vaultItemPayload, 0, len(set))
	for _, i := range set {
		out = append(out, makeVaultItemPayload(i))
	}

	api.Send(w, r, map[string]interface{}{
		"set": out,
		"filter": map[string]interface{}{
			"limit": f.Limit,
			"total": f.Total,
		},
	})
}

func (Vault) Create(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	var in saveVaultItemRequest
	if err = json.Unmarshal(body, &in); err != nil {
		api.Send(w, r, errors.InvalidData("invalid JSON: %v", err))
		return
	}

	i, err := service.DefaultVault.Create(r.Context(), &types.VaultItem{
		Kind:     in.Kind,
		Name:     in.Name,
		Username: in.Username,
		Secret:   in.Secret,
		URL:      in.URL,
		Notes:    in.Notes,
		Tags:     in.Tags,
	})
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, makeVaultItemPayload(i))
}

func (Vault) FindByID(w http.ResponseWriter, r *http.Request) {
	i, err := service.DefaultVault.FindByID(r.Context(), payload.ParseUint64(chi.URLParam(r, "itemID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, makeVaultItemPayload(i))
}

func (Vault) Update(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	var in saveVaultItemRequest
	if err = json.Unmarshal(body, &in); err != nil {
		api.Send(w, r, errors.InvalidData("invalid JSON: %v", err))
		return
	}

	i, err := service.DefaultVault.Update(r.Context(), &types.VaultItem{
		ID:       payload.ParseUint64(chi.URLParam(r, "itemID")),
		Kind:     in.Kind,
		Name:     in.Name,
		Username: in.Username,
		Secret:   in.Secret,
		URL:      in.URL,
		Notes:    in.Notes,
		Tags:     in.Tags,
	})
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, makeVaultItemPayload(i))
}

func (Vault) Delete(w http.ResponseWriter, r *http.Request) {
	if err := service.DefaultVault.Delete(r.Context(), payload.ParseUint64(chi.URLParam(r, "itemID"))); err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, api.OK())
}

func (Vault) Reveal(w http.ResponseWriter, r *http.Request) {
	secret, err := service.DefaultVault.Reveal(r.Context(), payload.ParseUint64(chi.URLParam(r, "itemID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, map[string]string{"secret": secret})
}

func (Vault) ListShares(w http.ResponseWriter, r *http.Request) {
	set, err := service.DefaultVault.ListShares(r.Context(), payload.ParseUint64(chi.URLParam(r, "itemID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	out := make([]vaultSharePayload, 0, len(set))
	for _, s := range set {
		out = append(out, makeVaultSharePayload(s))
	}

	api.Send(w, r, map[string]interface{}{"set": out})
}

func (Vault) SetShare(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	var in saveVaultShareRequest
	if err = json.Unmarshal(body, &in); err != nil {
		api.Send(w, r, errors.InvalidData("invalid JSON: %v", err))
		return
	}

	s, err := service.DefaultVault.SetShare(r.Context(), payload.ParseUint64(chi.URLParam(r, "itemID")), &types.VaultShare{
		UserID: in.UserID,
		RoleID: in.RoleID,
		Level:  in.Level,
	})
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, makeVaultSharePayload(s))
}

func (Vault) RemoveShare(w http.ResponseWriter, r *http.Request) {
	err := service.DefaultVault.RemoveShare(r.Context(),
		payload.ParseUint64(chi.URLParam(r, "itemID")),
		payload.ParseUint64(chi.URLParam(r, "shareID")),
	)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, api.OK())
}

func (Vault) ListVersions(w http.ResponseWriter, r *http.Request) {
	set, err := service.DefaultVault.ListVersions(r.Context(), payload.ParseUint64(chi.URLParam(r, "itemID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	out := make([]vaultVersionPayload, 0, len(set))
	for _, v := range set {
		out = append(out, makeVaultVersionPayload(v))
	}

	api.Send(w, r, map[string]interface{}{"set": out})
}

func (Vault) RestoreVersion(w http.ResponseWriter, r *http.Request) {
	i, err := service.DefaultVault.RestoreVersion(r.Context(),
		payload.ParseUint64(chi.URLParam(r, "itemID")),
		payload.ParseUint64(chi.URLParam(r, "versionID")),
	)
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, makeVaultItemPayload(i))
}

func (Vault) RotateKeys(w http.ResponseWriter, r *http.Request) {
	count, err := service.DefaultVault.Reencrypt(r.Context())
	if err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, map[string]uint64{"count": count})
}

func MountVaultRoutes(r chi.Router) {
	v := Vault{}
	r.Route("/vault", func(r chi.Router) {
		r.Post("/rotate-keys", v.RotateKeys)

		r.Route("/items", func(r chi.Router) {
			r.Get("/", v.List)
			r.Post("/", v.Create)

			r.Route("/{itemID}", func(r chi.Router) {
				r.Get("/", v.FindByID)
				r.Put("/", v.Update)
				r.Delete("/", v.Delete)
				r.Post("/reveal", v.Reveal)

				r.Route("/shares", func(r chi.Router) {
					r.Get("/", v.ListShares)
					r.Put("/", v.SetShare)
					r.Delete("/{shareID}", v.RemoveShare)
				})

				r.Route("/versions", func(r chi.Router) {
					r.Get("/", v.ListVersions)
					r.Post("/{versionID}/restore", v.RestoreVersion)
				})
			})
		})
	})
}
