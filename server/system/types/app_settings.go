package types

import (
	"fmt"
	"strings"
	"time"
)

const (
	oidcProviderPrefix = "openid-connect." // must match const in "github.com/madnikulin50/lowcode/server/auth/external" external.go

	ExternalProviderUsageIdentity = "identity"
	ExternalProviderUsageAPI      = "api"
)

type (
	// AppSettings type is structured representation of all application settings
	//
	// Raw settings keys are hyphen (kebab) case, separated with a dot (.) that indicates sub-level
	// JSON properties for settings are NOT converted (lower-cased, etc...)
	// Use `json:"-"` tag to hide settings on REST endpoint
	AppSettings struct {
		Privacy struct {
			Mask struct {
				// Enable masking of user's email (value replaced with ######)
				Email bool

				// Enable masking of user's name (value replaced with ######)
				Name bool
			}
		} `json:"-"`

		General struct {
			Mail struct {
				Logo   string
				Header string `kv:"header.en"`
				Footer string `kv:"footer.en"`
			}
		} `json:"-"`

		SMTP struct {
			Servers []SmtpServers `json:"-" kv:"servers,final"`
		} `json:"-" kv:"smtp"`

		Auth struct {
			Internal struct {
				// Is internal authentication (username + password) enabled
				Enabled bool `json:"-"`

				Signup struct {
					// Can users register
					Enabled bool

					// Users must confirm their emails when signing-up
					EmailConfirmationRequired bool `kv:"email-confirmation-required"`
				} `json:"-"`

				// Can users reset their passwords
				PasswordReset struct{ Enabled bool } `json:"-" kv:"password-reset"`

				// When enabled, users added via CLI will receive an email with a link to reset their password.
				SendUserInviteEmail struct {
					Enabled bool
					Expires uint
				} `kv:"send-user-invite-email" json:"sendUserInviteEmail"`

				// PasswordCreate setting for create password for user via generated link with token
				// If user has no password then link redirects to create password page
				// Otherwise it redirects to profile page of that user
				// link can be generated through useradd cli command with `make-password-link` flag
				PasswordCreate struct {
					Enabled bool
					Expires uint
				} `json:"-" kv:"password-create"`

				// Splits credentials check into 2 parts
				// If user has password credentials it offers him to enter the password
				// Otherwise we offer the user to choose among the enabled external providers
				// If only one ext. provider is enabled, user is automatically redirected there
				SplitCredentialsCheck bool `json:"-" kv:"split-credentials-check"`

				PasswordConstraints PasswordConstraints `kv:"password-constraints" json:"passwordConstraints"`

				ProfileAvatar struct{ Enabled bool } `kv:"profile-avatar" json:"profile-avatar"`
			} `json:"internal"`

			External struct {
				// Is external authentication
				Enabled bool `json:"enabled"`

				// Saml
				Saml struct {
					Enabled bool

					// IdP name used on the login form
					Name string `kv:"name"`

					// SAML certificate
					Cert string `kv:"cert"`

					// SAML certificate private key
					Key string `kv:"key"`

					// Sign AuthNRequest and assertion
					SignRequests bool `kv:"sign-requests"`

					// Signature method for signing
					SignMethod string `kv:"sign-method"`

					// Post or redirect binding
					Binding string `kv:"binding"`

					// Identity provider settings
					IDP struct {
						URL string `kv:"url"`

						// identifier payload from idp
						IdentName       string `kv:"ident-name"`
						IdentHandle     string `kv:"ident-handle"`
						IdentIdentifier string `kv:"ident-identifier"`
					} `kv:"idp"`

					Security ExternalAuthProviderSecurity `json:"-" kv:"security,final"`
				} `json:"-"`

				// all external providers we know
				Providers ExternalAuthProviderSet `json:"providers"`
			} `json:"external"`

			AutoLogOut struct {
				Enabled bool `kv:"enabled" json:"enabled"`
				Timeout int  `kv:"timeout" json:"timeout"`
			} `json:"autoLogout" kv:"auto-logout"`

			MultiFactor struct {
				EmailOTP struct {
					// Can users use email for MFA
					Enabled bool

					// Is MFA with email enforced?
					Enforced bool

					// Require fresh Email OTP on every client authorization
					// Strict bool

					Expires uint
				} `kv:"email-otp"`

				TOTP struct {
					// Can users use TOTP for MFA
					Enabled bool

					// Is MFA with TOTP enforced?
					Enforced bool

					// Require fresh TOTP on every client authorization
					// Strict bool

					// TOTP issuer, defaults to "LowCoooode"
					Issuer string
				} `kv:"totp"`
			} `json:"-" kv:"multi-factor"`

			Mail struct {
				FromAddress string `kv:"from-address"`
				FromName    string `kv:"from-name"`
			} `json:"-"`

			// Auth Background Image settings
			UI struct {
				BackgroundImageSrc string `kv:"background-image-src" json:"backgroundImageSrc"`
				Styles             string `kv:"styles" json:"styles"`
			} `kv:"ui" json:"ui"`
		} `json:"auth"`

		Compose struct {
			// Compose UI settings
			UI struct {
				// Sidebar specific settings
				Sidebar struct {
					// Hide namespace list
					HideNamespaceList bool `json:"hideNamespaceList"`

					// Hide namespace link at the end of the list
					HideNamespaceListLink bool `json:"hideNamespaceListLink"`
				} `kv:"sidebar,final" json:"sidebar"`

				// Record toolbar specific settings
				RecordToolbar struct {
					HideNew    bool `json:"hideNew"`
					HideEdit   bool `json:"hideEdit"`
					HideSubmit bool `json:"hideSubmit"`
					HideDelete bool `json:"hideDelete"`
					HideClone  bool `json:"hideClone"`
					HideBack   bool `json:"hideBack"`
				} `kv:"record-toolbar,final" json:"record-toolbar"`
			} `kv:"ui" json:"ui"`

			// Attachment storage settings, shared across record/page/icon/
			// namespace attachments (each of those still has its own
			// per-kind MaxSize/Mimetypes below).
			Attachments struct {
				// DefaultDriver selects the objstore.Store backend used for
				// new attachments when a module File-field doesn't specify
				// its own "storageDriver" option: "db" (default — file
				// content stored in the database), "plain" (disk), or
				// "minio" (S3-compatible).
				DefaultDriver string `kv:"default-driver" json:"defaultDriver"`
			} `kv:"attachments" json:"attachments"`

			// Record related settings
			Record struct {
				// @todo implementation
				Attachments struct {
					// What is max size (in MB, so: MaxSize x 2^20)
					MaxSize uint `kv:"max-size"`

					// List of mime-types we support,
					Mimetypes []string
				}
			}

			// Page related settings
			Page struct {
				// @todo implementation
				Attachments struct {
					// What is max size (in MB, so: MaxSize x 2^20)
					MaxSize uint `kv:"max-size"`

					// List of mime-types we support,
					Mimetypes []string
				}
			}

			// Icon related settings
			Icon struct {
				// @todo implementation
				Attachments struct {
					// What is max size (in MB, so: MaxSize x 2^20)
					MaxSize uint `kv:"max-size"`

					// List of mime-types we support,
					Mimetypes []string
				}
			}

			// Namespace related settings
			Namespace struct {
				Attachments struct {
					// What is max size (in MB, so: MaxSize x 2^20)
					MaxSize uint `kv:"max-size"`

					// List of mime-types we support,
					Mimetypes []string
				}
			}
		} `kv:"compose" json:"compose"`

		// Federation settings
		Federation struct {
			// This only holds the value of FEDERATION_ENABLED for now
			//
			Enabled bool `kv:"-" json:"enabled"`
		} `kv:"federation" json:"federation"`

		// Integration gateway settings
		Apigw ApigwSettings `kv:"apigw" json:"apigw"`

		CodeSnippets []struct{ CodeSnippet } `kv:"code-snippets" json:"codeSnippets"`

		// UserInterface settings
		UI struct {
			MainLogo string `kv:"main-logo" json:"mainLogo"`
			IconLogo string `kv:"icon-logo" json:"iconLogo"`

			Sidebar struct {
				// General sidebar settings
				Disabled bool `json:"disabled"`
			} `kv:"sidebar,final" json:"sidebar"`

			Studio struct {
				SassInstalled bool `kv:"sass-installed" json:"sass-installed"`

				Themes    []struct{ Theme } `kv:"themes" json:"themes"`
				CustomCSS []struct{ Theme } `kv:"custom-css" json:"customCSS"`
			} `kv:"studio" json:"studio"`

			Topbar struct {
				HideAppSelector        bool `json:"hideAppSelector"`
				HideHelp               bool `json:"hideHelp"`
				HideForumLink          bool `json:"hideForumLink"`
				HideDocumentationLink  bool `json:"hideDocumentationLink"`
				HideFeedbackLink       bool `json:"hideFeedbackLink"`
				HideProfile            bool `json:"hideProfile"`
				HideChangePasswordLink bool `json:"hideChangePasswordLink"`
				HideProfileLink        bool `json:"hideProfileLink"`
				HideThemeSelector      bool `json:"hideThemeSelector"`
				HideNotifications      bool `json:"hideNotifications"`
				ShowSearch             bool `json:"showSearch"`
				ShowDrafts             bool `json:"showDrafts"`

				HelpLinks []struct {
					Handle string `json:"handle"`
					URL    string `json:"url"`
					NewTab bool   `json:"newTab"`
				} `json:"helpLinks"`

				ProfileLinks []struct {
					Handle string `json:"handle"`
					URL    string `json:"url"`
					NewTab bool   `json:"newTab"`
				} `json:"profileLinks"`
			} `kv:"topbar,final" json:"topbar"`

			Charts struct {
				ColorSchemes []struct {
					ID     string   `json:"id"`
					Name   string   `json:"name"`
					Colors []string `json:"colors"`
				} `kv:"colorSchemes" json:"colorSchemes"`
			} `kv:"charts" json:"charts"`

			Location struct {
				GeoSearchProvider string `json:"geoSearchProvider"`
				GeoSearchApiKey   string `json:"geoSearchApiKey"`
			} `kv:"location,final" json:"location"`

			// Map tile source (online OSM or local/offline tile URL)
			Map struct {
				// online | local — when online and TileURL empty, CMap uses public OSM tiles
				TileSource string `json:"tileSource"`
				// Leaflet URL template, e.g. https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png
				// or /tiles/{z}/{x}/{y}.png for a local tileserver
				TileURL string `json:"tileURL"`
				MinZoom uint   `json:"minZoom"`
				MaxZoom uint   `json:"maxZoom"`
				// HTML attribution shown on the map
				Attribution string `json:"attribution"`
			} `kv:"map,final" json:"map"`
		} `kv:"ui" json:"ui"`

		ResourceTranslations struct {
			// List of all languages (resource translations) enabled and
			// available for resource translations (these are module names,
			// field labels, descriptions, ...)

			// This is always a subset of all languages available
			// in the instance (LOCALE_LANGUAGES)
			//
			// Note: later, we will enable this to contain languages
			//       that are not part of LOCALE_LANGUAGES
			//
			// 1st language in the set is also a default one
			//
			// IsEmpty slice defaults to LOCALE_LANGUAGES
			Languages []string `kv:"languages" json:"languages"`
		} `kv:"resource-translations" json:"resourceTranslations"`

		Discovery struct {
			// Enable indexing
			Enabled bool `kv:"enabled" json:"enabled"`

			SystemUsers struct {
				// Enable indexing of users
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"system-users" json:"system-users"`

			SystemApplications struct {
				// Enable indexing of applications
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"system-applications" json:"system-applications"`

			SystemRoles struct {
				// Enable indexing of roles
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"system-roles" json:"system-roles"`

			SystemTemplates struct {
				// Enable indexing of templates
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"system-templates" json:"system-templates"`

			AutomationWorkflows struct {
				// Enable indexing of workflows
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"automation-workflows" json:"automation-workflows"`

			ComposeNamespaces struct {
				// Enable indexing of compose namespaces
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"compose-namespaces" json:"compose-namespaces"`

			ComposeCharts struct {
				// Enable indexing of compose charts
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"compose-charts" json:"compose-charts"`

			ComposePages struct {
				// Enable indexing of compose pages
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"compose-pages" json:"compose-pages"`

			ComposeModules struct {
				// Enable indexing of compose modules
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"compose-modules" json:"compose-modules"`

			ComposeRecords struct {
				// Enable indexing of compose records
				Enabled bool `kv:"enabled" json:"enabled"`
			} `kv:"compose-records" json:"compose-records"`
		} `kv:"discovery" json:"discovery"`

		// AI / Ollama model catalog and role defaults (admin-managed)
		AI AISettings `kv:"ai" json:"ai"`
	}

	// AISettings controls which Ollama models are available and which role
	// uses which model by default (compose chat, MCP agents, etc.).
	AISettings struct {
		// Master switch for AI features in UIs that respect the catalog.
		Enabled bool `kv:"enabled" json:"enabled"`

		// Optional Ollama base URL override (empty → OLLAMA_URL → OLLAMA_HOST → localhost).
		OllamaURL string `kv:"ollama-url" json:"ollamaURL"`

		// Catalog of known models. Empty catalog = no filter (all Ollama chat models).
		Catalog []AIModelCatalogEntry `kv:"catalog,final" json:"catalog"`

		Roles AIModelRoles `kv:"roles" json:"roles"`

		// Optional named AI agents. Empty = built-in catalog (crud-agent, assistant, …).
		Agents []AIAgentEntry `kv:"agents,final" json:"agents"`

		// External HTTP toolkits (GET {url}/meta). Empty = env seed (CMDB/BACKUP/INVEST_AGENT_URL).
		Toolkits []AIToolkitEntry `kv:"toolkits,final" json:"toolkits"`

		// EmbedModel — модель эмбеддингов для RAG (страницы и документы
		// работников). Пусто — nomic-embed-text. Запросы идут через пул
		// LLM-серверов, при отсутствии модели в пуле — напрямую в Ollama.
		EmbedModel string `kv:"embed-model" json:"embedModel"`

		// JournalRetentionDays — срок хранения записей журнала запусков
		// работников и конвейеров, в днях. 0 — 90 дней.
		JournalRetentionDays int `kv:"journal-retention-days" json:"journalRetentionDays"`

		// MaxConcurrentPipelines — семафор одновременных запусков конвейеров.
		// 0 — 2.
		MaxConcurrentPipelines int `kv:"max-concurrent-pipelines" json:"maxConcurrentPipelines"`

		// Web search for AI workers via a SearXNG-compatible service
		// (RustXNG and alike). Disabled by default.
		WebSearch WebSearchSettings `kv:"web-search" json:"web-search"`
	}

	// WebSearchSettings — интернет-поиск для ИИ-работников через
	// SearXNG-совместимый сервис (основной целевой — RustXNG). Выключен по
	// умолчанию: и глобальный выключатель, и адрес не заданы.
	WebSearchSettings struct {
		// Глобальный выключатель: полностью запрещает поиск для всех работников.
		Enabled bool `kv:"enabled" json:"enabled"`

		// Адрес сервиса, например http://rustxng:8080. Пусто — поиск не настроен.
		URL string `kv:"url" json:"url"`

		// Необязательный токен авторизации.
		Token string `kv:"token" json:"token"`

		// Таймаут запроса в секундах; 0 — значение по умолчанию (10 с).
		Timeout int `kv:"timeout" json:"timeout"`

		// Максимум результатов в одном вызове; 0 — значение по умолчанию (10).
		MaxResults int `kv:"max-results" json:"maxResults"`
	}

	AIModelCatalogEntry struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		Label   string `json:"label,omitempty"`
		Note    string `json:"note,omitempty"`
	}

	AIModelRoles struct {
		ComposeChat    string `kv:"compose-chat" json:"composeChat"`
		MCPAgent       string `kv:"mcp-agent" json:"mcpAgent"`
		AutomationChat string `kv:"automation-chat" json:"automationChat"`
		RulesgoAI      string `kv:"rulesgo-ai" json:"rulesgoAi"`
	}

	AIAgentEntry struct {
		Handle      string   `json:"handle"`
		Enabled     *bool    `json:"enabled,omitempty"`
		Description string   `json:"description,omitempty"`
		Prompt      string   `json:"prompt,omitempty"`
		Model       string   `json:"model,omitempty"`
		Toolkits    []string `json:"toolkits,omitempty"`
		// Skills the agent may load, by handle; "*" for all of them
		Skills   []string `json:"skills,omitempty"`
		MaxSteps int      `json:"maxSteps,omitempty"`
		Confirm  bool     `json:"confirm,omitempty"`
	}

	AIToolkitEntry struct {
		Handle  string `json:"handle"`
		URL     string `json:"url"`
		Enabled *bool  `json:"enabled,omitempty"`
		Token   string `json:"token,omitempty"`
	}

	ExternalAuthProviderSet []*ExternalAuthProvider

	ExternalAuthProvider struct {
		Enabled     bool   `json:"enabled"`
		Handle      string `json:"handle"`
		Label       string `json:"label"`
		Key         string `json:"-"`
		Secret      string `json:"-"`
		Scope       string `json:"scope"`
		RedirectUrl string `json:"-" kv:"redirect"`
		IssuerUrl   string `json:"-" kv:"issuer"`
		Weight      int    `json:"-"`

		// potentially just use home-brew scopes?
		Usage []string `json:"usage" kv:"usage"`

		Security ExternalAuthProviderSecurity `json:"-" kv:"security,final"`
	}

	ExternalAuthProviderSecurity struct {
		// Subset of roles, permitted to be used with this client
		// when authorizing via this auth provider.
		//
		// IDs are intentionally stored as strings to support JS (int64 only)
		//
		PermittedRoles []string `json:"permittedRoles,omitempty"`

		// Subset of roles, prohibited to be used with this client
		// when authorizing via this auth provider.
		//
		// IDs are intentionally stored as strings to support JS (int64 only)
		//
		ProhibitedRoles []string `json:"prohibitedRoles,omitempty"`

		// Set of additional roles that are forced on this user
		// when authorizing via this auth provider.
		//
		// IDs are intentionally stored as strings to support JS (int64 only)
		ForcedRoles []string `json:"forcedRoles,omitempty"`

		// Map external roles or groups to internal
		//
		// If IdP provides a list of roles (groups) along side authenticated user
		// these roles can be mapped to the valid local roles
		//
		// @todo implement mapped roles
		// MappedRoles map[string]string `json:"mappedRoles,omitempty"`
	}

	Theme struct {
		ID     string `json:"id"`
		Values string `json:"values"`
	}

	CodeSnippet struct {
		Name    string `json:"name"`
		Script  string `json:"script"`
		Enabled bool   `json:"enabled"`
	}

	SmtpServers struct {
		Host          string `json:"host"`
		Port          int    `json:"port,string"`
		User          string `json:"user"`
		Pass          string `json:"pass"`
		From          string `json:"from"`
		TlsInsecure   bool   `json:"tlsInsecure"`
		TlsServerName string `json:"tlsServerName"`
	}

	ApigwSettings struct {
		Enabled bool `kv:"enabled" json:"enabled"`

		Profiler struct {
			Enabled bool `kv:"enabled" json:"enabled"`
			Global  bool `kv:"global" json:"global"`
		} `kv:"profiler" json:"profiler"`

		Proxy struct {
			FollowRedirects bool          `kv:"follow-redirects" json:"follow-redirects"`
			OutboundTimeout time.Duration `kv:"outbound-timeout" json:"outbound-timeout"`
		} `kv:"proxy" json:"proxy"`
	}

	PasswordConstraints struct {
		// Should the environment not enforce the constraints
		PasswordSecurity bool `kv:"-" json:"passwordSecurity"`

		// The min password length
		MinLength uint `kv:"min-length" json:"minLength"`

		// Minimum number of uppercase letters in password
		MinUpperCase uint `kv:"min-upper-case" json:"minUpperCase"`

		// Minimum number of lowercase letters in password
		MinLowerCase uint `kv:"min-lower-case" json:"minLowerCase"`

		// The min number of numeric characters
		MinNumCount uint `kv:"min-num-count" json:"minNumCount"`

		// The min number of special characters
		MinSpecialCount uint `kv:"min-special-count" json:"minSpecialCount"`
	}
)

// WithDefaults sets defaults on copy (!!) of settings
// to avoid any unintended corruption or leaks
func (cs AppSettings) WithDefaults() *AppSettings {
	if len(strings.TrimSpace(cs.UI.IconLogo)) == 0 {
		cs.UI.IconLogo = "/assets/icon.svg"
	}
	if len(strings.TrimSpace(cs.UI.MainLogo)) == 0 {
		cs.UI.MainLogo = "/assets/logo.svg"
	}

	if len(strings.TrimSpace(cs.Compose.Attachments.DefaultDriver)) == 0 {
		cs.Compose.Attachments.DefaultDriver = "db"
	}

	return &cs
}

func (set *ExternalAuthProvider) ValidConfiguration() bool {
	if !set.Enabled || set.Handle == "" || set.Key == "" || set.Secret == "" {
		return false
	}

	if strings.HasPrefix(set.Handle, oidcProviderPrefix) && set.IssuerUrl == "" {
		// OIDC IdPs need to have issuer URL
		return false
	}

	return true
}

// DecodeKV translates settings' KV into internal system external auth settings
func (set *ExternalAuthProviderSet) DecodeKV(kv SettingsKV, prefix string) (err error) {
	if *set == nil {
		*set = ExternalAuthProviderSet{}
	}

	// create standard provider set
	permanent := map[string]bool{"github": true, "facebook": true, "google": true, "linkedin": true, "nylas": true}
	// and make a working copy
	providers := make(map[string]bool)
	for k, v := range permanent {
		providers[k] = v
	}

	// remove prefix
	kv = kv.CutPrefix(prefix + ".")

	// add all additional providers (prefixed with "openid-connect.")
	for p := range kv {
		if !strings.HasPrefix(p, oidcProviderPrefix) {
			continue
		}

		l := len(oidcProviderPrefix)
		dotPos := strings.Index(p[l:], ".") + l
		if dotPos > 0 {
			providers[p[:dotPos]] = true
		}
	}

	// go over all added providers again add decode KV into each one
	for handle := range providers {
		p := (*set).FindByHandle(handle)
		if p == nil {
			p = &ExternalAuthProvider{Handle: handle}
			*set = append(*set, p)
		}

		err = DecodeKV(kv.CutPrefix(handle+"."), p)
		if err != nil {
			return
		}
	}

	// Cleanup
	var clean = ExternalAuthProviderSet{}
	for _, p := range *set {
		if p.empty() && !permanent[p.Handle] {
			continue
		}

		if p.Label == "" {
			switch p.Handle {
			case "github":
				p.Label = "GitHub"
			case "nylas":
				p.Label = "Nylas"
			case "linkedin":
				p.Label = "LinkedIn"
			case "corteza-iam", "corteza", "corteza-one":
				// Some legacy provider naming
				p.Label = "LowCoooode IAM"
			case "crust-iam", "crust", "crust-unify":
				// Some legacy provider naming
				p.Label = "Crust IAM"
			default:
				if strings.HasPrefix(p.Handle, oidcProviderPrefix) {
					p.Label = strings.Title(p.Handle[len(oidcProviderPrefix):])
				} else {
					p.Label = strings.Title(p.Handle)
				}
			}
		}

		clean = append(clean, p)
	}

	*set = clean

	return
}

func (set ExternalAuthProviderSet) FindByHandle(handle string) *ExternalAuthProvider {
	for p := range set {
		if set[p].Handle == handle {
			return set[p]
		}
	}

	return nil
}

func (set ExternalAuthProviderSet) Len() int      { return len(set) }
func (set ExternalAuthProviderSet) Swap(i, j int) { set[i], set[j] = set[j], set[i] }
func (set ExternalAuthProviderSet) Less(i, j int) bool {
	if set[i].Weight != set[j].Weight {
		// Sort by weight
		return set[i].Weight < set[j].Weight
	}

	if set[i].Label+set[j].Label != "" {
		// If at least one of the
		return set[i].Label < set[j].Label
	}

	return set[i].Handle < set[j].Handle
}

// Returns enabled providers, sorted with their redirect-URLs set...
func (set ExternalAuthProviderSet) Valid() (out ExternalAuthProviderSet) {
	for _, eap := range set {
		if eap.empty() || !eap.Enabled {
			continue
		}

		out = append(out, eap)
	}

	return
}

var _ KVDecoder = &ExternalAuthProviderSet{}

func (eap ExternalAuthProvider) EncodeKV() (vv SettingValueSet, err error) {
	if eap.Handle == "" {
		return nil, fmt.Errorf("cannot encode external auth provider without handle")
	}
	var (
		prefix = "auth.external.providers." + eap.Handle + "."
		pairs  = map[string]interface{}{
			"enabled":  eap.Enabled,
			"label":    eap.Label,
			"key":      eap.Key,
			"secret":   eap.Secret,
			"scope":    eap.Scope,
			"issuer":   eap.IssuerUrl,
			"redirect": eap.RedirectUrl,
			"weight":   eap.Weight,
		}
	)

	for key, value := range pairs {
		v := &SettingValue{Name: prefix + key}

		if err = v.SetSetting(value); err != nil {
			return
		}

		vv = append(vv, v)
	}

	return
}

// returns true if all relevant props are empty
func (eap ExternalAuthProvider) empty() bool {
	return len(
		eap.RedirectUrl+
			eap.Secret+
			eap.Key,
	) == 0
}
