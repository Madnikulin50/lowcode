package types

import (
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
)

// Лицензирование пространств и агентов (specs/010-namespace-agent-licensing).
//
// LicenseActivation — неизменяемый журнал принятых на этой инсталляции
// подписанных вендором токенов (LIC1...): когда активирован, кем, хеш/текст
// токена для повторной проверки подписи. Поле Token наружу не сериализуется
// (json:"-"). Права вычисляются только из повторно проверенного подписанного
// токена, а не из денормализованных колонок.
//
// LicenseState — singleton (id = LicenseStateSingletonID) с указателем на
// активную активацию и высоким водоразделом внутреннего времени.
//
// LicenseNamespace — активные резервирования лицензионных слотов за
// пространствами compose. Строка удаляется физически при снятии слота или
// мягком удалении пространства; лицензионная машина состояний никогда не
// меняет Namespace.Enabled и не удаляет данные.

const LicenseStateSingletonID uint64 = 1

type (
	LicenseActivation struct {
		ID       uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		LicenseRef string `json:"licenseRef" schema:"col=license_ref,dal=text:36"`
		Serial     string `json:"serial" schema:"col=serial,dal=text:64"`
		Revision   uint64 `json:"revision" schema:"col=revision,dal=number:default0"`

		Customer string `json:"customer" schema:"col=customer,dal=text:255"`

		// Token — нормализованный подписанный токен LIC1... В API не уходит никогда.
		Token       string `json:"-" schema:"col=token,dal=text"`
		TokenSHA256 string `json:"tokenSHA256" schema:"col=token_sha256,dal=text:64"`

		IssuedAt  time.Time  `json:"issuedAt" schema:"col=issued_at,dal=timestamp"`
		NotBefore *time.Time `json:"notBefore,omitempty" schema:"col=not_before,dal=timestamp:nil"`
		ExpiresAt *time.Time `json:"expiresAt,omitempty" schema:"col=expires_at,dal=timestamp:nil"`

		GraceHours int `json:"graceHours" schema:"col=grace_hours,dal=number:default0"`

		BindingMode     string `json:"bindingMode" schema:"col=binding_mode,dal=text:16"`
		BindingSource   string `json:"bindingSource" schema:"col=binding_source,dal=text:64"`
		FingerprintHash string `json:"fingerprintHash" schema:"col=fingerprint_hash,dal=text:80"`

		ActivatedAt time.Time `json:"activatedAt" schema:"col=activated_at,dal=timestamp:now"`
		ActivatedBy uint64    `json:"activatedBy" schema:"col=activated_by,dal=userref"`
	}

	LicenseActivationFilter struct {
		ID          []uint64 `json:"id"`
		LicenseRef  string   `json:"licenseRef"`
		Serial      string   `json:"serial"`
		TokenSHA256 string   `json:"tokenSHA256"`
		Query       string   `json:"query"`

		// Check fn is called by store backend for each resource found function can
		// modify the resource and return false if store should not return it
		//
		// Store then loads additional resources to satisfy the paging parameters
		Check func(*LicenseActivation) (bool, error) `json:"-"`

		// Standard helpers for paging and sorting
		filter.Sorting
		filter.Paging
	}

	// LicenseState — singleton-состояние установки (всегда id = 1).
	LicenseState struct {
		ID                 uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		ActiveActivationID uint64 `json:"activeActivationID,string" schema:"col=active_activation_id,dal=ref:corteza::system:license-activation:default0"`

		LastObservedAt *time.Time `json:"lastObservedAt,omitempty" schema:"col=last_observed_at,dal=timestamp:nil"`
		UpdatedAt      *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil"`
	}

	LicenseStateFilter struct {
		ID []uint64 `json:"id"`

		// Check fn is called by store backend for each resource found function can
		// modify the resource and return false if store should not return it
		//
		// Store then loads additional resources to satisfy the paging parameters
		Check func(*LicenseState) (bool, error) `json:"-"`

		// Standard helpers for paging and sorting
		filter.Sorting
		filter.Paging
	}

	// LicenseNamespace — активный резерв лицензионного слота за пространством.
	LicenseNamespace struct {
		ID          uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		NamespaceID uint64 `json:"namespaceID,string" schema:"col=namespace_id,dal=ref:corteza::compose:namespace:default0"`

		// SlotKey: "s:<i>" при конечном лимите, "u:<rowID>" при безлимите.
		SlotKey string `json:"slotKey" schema:"col=slot_key,dal=text:32"`

		CreatedAt time.Time `json:"createdAt" schema:"col=created_at,dal=timestamp:now"`
		CreatedBy uint64    `json:"createdBy" schema:"col=created_by,dal=userref"`
	}

	LicenseNamespaceFilter struct {
		ID           []uint64 `json:"id"`
		NamespaceID  uint64   `json:"namespaceID"`
		NamespaceIDs []uint64 `json:"namespaceIDs"`
		SlotKey      string   `json:"slotKey"`

		// Check fn is called by store backend for each resource found function can
		// modify the resource and return false if store should not return it
		//
		// Store then loads additional resources to satisfy the paging parameters
		Check func(*LicenseNamespace) (bool, error) `json:"-"`

		// Standard helpers for paging and sorting
		filter.Sorting
		filter.Paging
	}

	LicenseActivationSet = []*LicenseActivation
	LicenseStateSet      = []*LicenseState
	LicenseNamespaceSet  = []*LicenseNamespace
)
