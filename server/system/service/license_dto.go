package service

// DTO лицензирования для REST (contracts/rest-api.md §2–3). Импортирует только
// pkg/license (FingerprintCandidate) и примитивы — без циклических зависимостей.

import (
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

type (
	LicensePermissions struct {
		Read     bool `json:"read"`
		Activate bool `json:"activate"`
		Assign   bool `json:"assign"`
	}

	LicenseStatusPayload struct {
		Mode             string               `json:"mode"`
		ConfiguredMode   string               `json:"configuredMode"`
		InvalidModeValue bool                 `json:"invalidModeValue"`
		State            string               `json:"state"`
		TokenState       string               `json:"tokenState"`
		DenyCode         string               `json:"denyCode"`
		ObservedCode     string               `json:"observedCode"`
		ExpiringSoon     bool                 `json:"expiringSoon"`
		ExpiresAt        *string              `json:"expiresAt"`
		GraceUntil       *string              `json:"graceUntil"`
		NotBefore        *string              `json:"notBefore"`
		ServerTime       string               `json:"serverTime"`
		CheckedAt        string               `json:"checkedAt"`
		Permissions      LicensePermissions   `json:"permissions"`
		Details          *LicenseAdminDetails `json:"details,omitempty"`
	}

	LicenseAdminDetails struct {
		Serial             string                  `json:"serial"`
		LicenseID          string                  `json:"licenseId"`
		Revision           uint64                  `json:"revision"`
		Customer           string                  `json:"customer"`
		IssuedAt           string                  `json:"issuedAt"`
		GraceHours         int                     `json:"graceHours"`
		Binding            *StatusBindingDetails   `json:"binding"`
		Limits             LicenseLimitsDetails    `json:"limits"`
		Agents             []LicenseAgentGrant     `json:"agents"`
		Workers            []LicenseWorkerGrant    `json:"workers"`
		Warn               LicenseWarnCounters     `json:"warn"`
		ActiveActivationID string                  `json:"activeActivationId"`
		Clock              LicenseClockDetails     `json:"clock"`
		StateFile          LicenseStateFileDetails `json:"stateFile"`
		ReloadError        string                  `json:"reloadError"`
	}

	StatusBindingDetails struct {
		Mode        string `json:"mode"`
		Source      string `json:"source"`
		Fingerprint string `json:"fingerprint"`
		Available   bool   `json:"available"`
		Matches     bool   `json:"matches"`
		WarningCode string `json:"warningCode"`
		CheckedAt   string `json:"checkedAt"`
	}

	LicenseLimitsDetails struct {
		MaxNamespaces  *uint64  `json:"maxNamespaces"`
		UsedSlots      int      `json:"usedSlots"`
		NamespaceSlugs []string `json:"namespaceSlugs"`
	}

	LicenseAgentGrant struct {
		Handle         string   `json:"handle"`
		NamespaceSlugs []string `json:"namespaceSlugs"`
	}

	// LicenseWorkerGrant — грант ИИ-работников (spec ai-worker-licensing):
	// ключ лицензирования, разрешённые namespace и число работников
	// платформы с этим ключом.
	LicenseWorkerGrant struct {
		Key            string   `json:"key"`
		NamespaceSlugs []string `json:"namespaceSlugs"`
		Workers        int      `json:"workers"`
	}

	LicenseWarnCounters struct {
		NamespaceViolations uint64 `json:"namespaceViolations"`
		AgentViolations     uint64 `json:"agentViolations"`
		WorkerViolations    uint64 `json:"workerViolations"`
	}

	LicenseClockDetails struct {
		LastObservedAt       *string `json:"lastObservedAt"`
		BackwardStepObserved bool    `json:"backwardStepObserved"`
	}

	LicenseStateFileDetails struct {
		Enabled     bool   `json:"enabled"`
		Path        string `json:"path"`
		WarningCode string `json:"warningCode"`
	}

	// ActiveBindingInfo — для GET /license/fingerprints (rest-api.md §3.1).
	ActiveBindingInfo struct {
		Mode              string `json:"mode"`
		Source            string `json:"source"`
		Status            string `json:"status"`
		CheckedAt         string `json:"checkedAt"`
		UnavailableReason string `json:"unavailableReason"`
	}

	LicensePrecheckPayload struct {
		Valid            bool                  `json:"valid"`
		CanActivate      bool                  `json:"canActivate"`
		Code             string                `json:"code"`
		Message          string                `json:"message"`
		StateIfActivated string                `json:"stateIfActivated"`
		TokenSHA256      string                `json:"tokenSHA256"`
		Serial           string                `json:"serial"`
		LicenseID        string                `json:"licenseId"`
		Revision         uint64                `json:"revision"`
		Binding          *StatusBindingDetails `json:"binding"`
		Limits           LicenseLimitsDetails  `json:"limits"`
		Conflicts        []LicenseSlotConflict `json:"conflicts"`
	}

	LicenseSlotConflict struct {
		NamespaceID string `json:"namespaceID"`
		Slug        string `json:"slug"`
		Code        string `json:"code"`
		ReasonCode  string `json:"reasonCode"`
	}

	LicenseNamespacesPayload struct {
		Items []LicenseNamespaceItem `json:"items"`
		Slots LicenseSlotsInfo       `json:"slots"`
	}

	LicenseNamespaceItem struct {
		NamespaceID    string `json:"namespaceID"`
		Slug           string `json:"slug"`
		Name           string `json:"name"`
		Enabled        bool   `json:"enabled"`
		Reserved       bool   `json:"reserved"`
		SlotKey        string `json:"slotKey,omitempty"`
		SlotIndex      *int   `json:"slotIndex"`
		LicenseAllowed bool   `json:"licenseAllowed"`
		Usable         bool   `json:"usable"`
		ReasonCode     string `json:"reasonCode"`
	}

	LicenseSlotsInfo struct {
		HasLimit       bool   `json:"hasLimit"`
		MaxNamespaces  uint64 `json:"maxNamespaces"`
		UsedSlots      int    `json:"usedSlots"`
		AvailableSlots *int   `json:"availableSlots"`
	}

	LicenseActivationsPayload struct {
		Items      []LicenseActivationItem `json:"items"`
		Limit      int                     `json:"limit"`
		NextCursor string                  `json:"nextCursor"`
		HasMore    bool                    `json:"hasMore"`
	}

	LicenseActivationItem struct {
		ActivationID    string `json:"activationID"`
		LicenseID       string `json:"licenseId"`
		Serial          string `json:"serial"`
		Revision        uint64 `json:"revision"`
		Customer        string `json:"customer"`
		TokenSHA256     string `json:"tokenSHA256"`
		IssuedAt        string `json:"issuedAt"`
		NotBefore       string `json:"notBefore"`
		ExpiresAt       string `json:"expiresAt"`
		GraceHours      int    `json:"graceHours"`
		BindingMode     string `json:"bindingMode"`
		BindingSource   string `json:"bindingSource"`
		FingerprintHash string `json:"fingerprintHash"`
		ActivatedAt     string `json:"activatedAt"`
		ActivatedBy     string `json:"activatedBy"`
		Active          bool   `json:"active"`
	}

	LicenseFingerprintsPayload struct {
		Candidates    []license.FingerprintCandidate `json:"candidates"`
		ActiveBinding *ActiveBindingInfo             `json:"activeBinding"`
	}

	LicenseRequestCodePayload struct {
		RequestCode string `json:"requestCode"`
		WarningCode string `json:"warningCode"`
	}
)
