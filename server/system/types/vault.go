package types

import (
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
)

// Встроенное хранилище секретов платформы (vault).
//
// VaultItem — элемент хранилища: пароль, ключ, токен или заметка. Поле
// Secret всегда хранится в БД шифротекстом (AES-256-GCM, AAD привязан к
// ID элемента — см. pkg/secrets VaultAAD) и наружу не сериализуется
// (json:"-"); сервис отдаёт его либо маской (secrets.Mask), либо —
// отдельным вызовом Reveal — открытым текстом, с записью в actionlog.
//
// Доступ: владелец (OwnerID) имеет полный доступ; VaultShare даёт доступ
// уровня read | reveal | manage другим пользователям/ролям; поверх —
// обычные RBAC-правила на ресурс corteza::system:vault-item (для
// администраторов).

// Уровни доступа по шерингу, от слабого к сильному.
const (
	VaultShareLevelRead   = "read"
	VaultShareLevelReveal = "reveal"
	VaultShareLevelManage = "manage"
)

type (
	VaultItem struct {
		ID      uint64 `json:"vaultItemID,string" schema:"col=id,dal=id,unique"`
		OwnerID uint64 `json:"ownerID,string" schema:"col=owner_id,store=rel_owner,dal=userref"`

		// Kind: password | secret | note | token | key | other
		Kind string `json:"kind" schema:"col=kind,dal=text:32"`

		Name     string `json:"name" schema:"col=name,dal=text:255"`
		Username string `json:"username,omitempty" schema:"col=username,dal=text:255"`

		// Secret — шифротекст значения. В API не уходит никогда.
		Secret string `json:"-" schema:"col=secret,dal=text"`

		URL   string `json:"url,omitempty" schema:"col=url,dal=text:1024"`
		Notes string `json:"notes,omitempty" schema:"col=notes,dal=text"`

		// Tags — запятая-разделённые метки для поиска
		Tags string `json:"tags,omitempty" schema:"col=tags,dal=text:255"`

		CreatedAt time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil,sortable"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" schema:"col=deleted_at,dal=timestamp:nil"`
	}

	VaultItemFilter struct {
		ItemID  []uint64     `json:"itemID"`
		OwnerID uint64       `json:"ownerID,string"`
		Kind    string       `json:"kind"`
		Query   string       `json:"query"`
		Tags    string       `json:"tags"`
		Deleted filter.State `json:"deleted"`

		// Check fn is called by store backend for each resource found function can
		// modify the resource and return false if store should not return it
		//
		// Store then loads additional resources to satisfy the paging parameters
		Check func(*VaultItem) (bool, error) `json:"-"`

		// Standard helpers for paging and sorting
		filter.Sorting
		filter.Paging
	}

	// VaultShare — выдача доступа к элементу пользователю или роли.
	// Заполнено ровно одно из UserID/RoleID.
	VaultShare struct {
		ID     uint64 `json:"shareID,string" schema:"col=id,dal=id,unique"`
		ItemID uint64 `json:"itemID,string" schema:"col=item_id,store=rel_item,dal=id"`

		UserID uint64 `json:"userID,string,omitempty" schema:"col=user_id,store=rel_user,dal=userref"`
		RoleID uint64 `json:"roleID,string,omitempty" schema:"col=role_id,store=rel_role,dal=ref:corteza::system:role:default0"`

		// Level: read | reveal | manage (VaultShareLevel*)
		Level string `json:"level" schema:"col=level,dal=text:16"`

		CreatedAt time.Time `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
	}

	VaultShareFilter struct {
		ShareID []uint64 `json:"shareID"`
		ItemID  uint64   `json:"itemID,string"`
		UserID  uint64   `json:"userID,string"`
		RoleID  uint64   `json:"roleID,string"`
		Level   string   `json:"level"`

		// Standard helpers for paging and sorting
		filter.Sorting
		filter.Paging
	}

	// VaultItemVersion — снимок значения элемента при каждом изменении
	// Secret. Value — шифротекст с тем же AAD, что и у элемента.
	VaultItemVersion struct {
		ID     uint64 `json:"versionID,string" schema:"col=id,dal=id,unique"`
		ItemID uint64 `json:"itemID,string" schema:"col=item_id,store=rel_item,dal=id"`

		Value string `json:"-" schema:"col=value,dal=text"`

		CreatedBy uint64    `json:"createdBy,string,omitempty" schema:"col=created_by,store=rel_creator,dal=userref"`
		CreatedAt time.Time `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
	}

	VaultItemVersionFilter struct {
		VersionID []uint64 `json:"versionID"`
		ItemID    uint64   `json:"itemID,string"`
		CreatedBy uint64   `json:"createdBy,string"`

		// Standard helpers for paging and sorting
		filter.Sorting
		filter.Paging
	}
)

// VaultShareLevelAtLeast сравнивает уровни: вернёт true если level >= want.
// Неизвестные уровни считаются самыми слабыми.
func VaultShareLevelAtLeast(level, want string) bool {
	order := map[string]int{
		VaultShareLevelRead:   1,
		VaultShareLevelReveal: 2,
		VaultShareLevelManage: 3,
	}
	return order[level] >= order[want]
}
