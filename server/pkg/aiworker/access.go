package aiworker

import (
	"context"
	"errors"
	"strconv"

	"github.com/madnikulin50/lowcode/server/pkg/license"
)

// Коды отказов, которые попадают в журнал запусков. Лицензионные отказы
// несут коды пакета license (worker_not_licensed и др.).
const (
	DenyNoPermission = "no_permission"
	DenyNamespace    = "namespace_not_allowed"
	DenyDisabled     = "worker_disabled"
	DenyLimit        = "limit_exceeded"
	DenySource       = "source_forbidden"
)

// Caller — кто вызывает работника и в каком namespace.
type Caller struct {
	UserID        uint64
	NamespaceID   uint64
	NamespaceSlug string
}

// DenyError — отказ в запуске со стабильным кодом.
type DenyError struct {
	Code    string
	Message string
}

func (e *DenyError) Error() string { return e.Code + ": " + e.Message }

// DenyCodeOf возвращает код отказа из err или пустую строку, если это не отказ.
func DenyCodeOf(err error) string {
	var de *DenyError
	if errors.As(err, &de) {
		return de.Code
	}
	return ""
}

// AllowsNamespace: пустой список означает «нигде», "*" — «любой namespace».
func (d Definition) AllowsNamespace(namespaceID uint64) bool {
	id := strconv.FormatUint(namespaceID, 10)
	for _, n := range d.Namespaces {
		if n == AllNamespaces || n == id {
			return true
		}
	}
	return false
}

// CallPermission отвечает, есть ли у вызывающего (identity берётся из ctx)
// право RBAC `call` на этого работника.
type CallPermission func(ctx context.Context, def Definition) bool

// LicenseChecker — часть license.Runtime, нужная работникам.
type LicenseChecker interface {
	CheckWorker(licenseKey, namespaceSlug string) error
	AllowsWorkerInList(licenseKey, namespaceSlug string) bool
	WorkerKeyLicensed(licenseKey string) bool
}

var _ LicenseChecker = (*license.Runtime)(nil)

// Gate решает, можно ли вызвать работника. Вызов разрешён, когда одновременно
// выполнены право `call` по RBAC, допуск namespace по списку работника,
// включённость и лицензия.
type Gate struct {
	// CanCall — проверка RBAC. nil означает отказ всем: доступ закрыт по
	// умолчанию.
	CanCall CallPermission

	// License — nil берёт глобальный license.Default().
	License LicenseChecker
}

func (g Gate) licenseChecker() LicenseChecker {
	if g.License != nil {
		return g.License
	}
	return license.Default()
}

// Authorize проверяет запуск. Порядок важен: сначала право и namespace, чтобы
// пользователь без права не узнавал по ответу, что работник отключён или не
// лицензирован. Определение def должно быть снимком на момент старта:
// изменения списка namespace после этого уже начатый запуск не затрагивают.
func (g Gate) Authorize(ctx context.Context, def Definition, caller Caller) error {
	if g.CanCall == nil || !g.CanCall(ctx, def) {
		return &DenyError{Code: DenyNoPermission, Message: "нет права вызова этого работника"}
	}
	if !def.AllowsNamespace(caller.NamespaceID) {
		return &DenyError{Code: DenyNamespace, Message: "работник не разрешён в этом пространстве"}
	}
	if !def.Enabled {
		return &DenyError{Code: DenyDisabled, Message: "работник отключён"}
	}
	if err := g.licenseChecker().CheckWorker(def.LicenseKey(), caller.NamespaceSlug); err != nil {
		return licenseDenial(err)
	}
	return nil
}

// licenseDenial превращает ошибку лицензии в отказ с её стабильным кодом.
func licenseDenial(err error) *DenyError {
	var ce *license.CodeError
	if errors.As(err, &ce) {
		return &DenyError{Code: ce.Code, Message: ce.Message}
	}
	return &DenyError{Code: license.CodeWorkerNotLicensed, Message: err.Error()}
}

// Callable отбирает работников, которых можно предложить для вызова в
// namespace вызывающего: право `call`, допуск namespace, включённость и, в
// режиме enforce, лицензия. Работники без права вызова в списке не появляются
// совсем.
func (g Gate) Callable(ctx context.Context, defs []Definition, caller Caller) []Definition {
	lic := g.licenseChecker()
	out := make([]Definition, 0, len(defs))
	for _, def := range defs {
		if g.CanCall == nil || !g.CanCall(ctx, def) {
			continue
		}
		if !def.AllowsNamespace(caller.NamespaceID) || !def.Enabled {
			continue
		}
		if !lic.AllowsWorkerInList(def.LicenseKey(), caller.NamespaceSlug) {
			continue
		}
		out = append(out, def)
	}
	return out
}

// ManagedEntry — строка списка администратора.
type ManagedEntry struct {
	Definition Definition
	// Unlicensed — пометка «не лицензирован»: работник виден и редактируется,
	// но для вызова не предлагается.
	Unlicensed bool
}

// Managed готовит список для управления: все переданные работники, без
// фильтра по праву вызова и лицензии (чтение и настройку лицензия не
// блокирует), с пометкой о лицензии. Право на чтение списка проверяет
// вызывающий.
func (g Gate) Managed(defs []Definition) []ManagedEntry {
	lic := g.licenseChecker()
	out := make([]ManagedEntry, 0, len(defs))
	for _, def := range defs {
		out = append(out, ManagedEntry{
			Definition: def,
			Unlicensed: !lic.WorkerKeyLicensed(def.LicenseKey()),
		})
	}
	return out
}

// Clone возвращает копию, не разделяющую срезы с оригиналом: снимок
// определения на момент старта не должен меняться вместе с хранилищем.
func (d Definition) Clone() Definition {
	d.Namespaces = append([]string(nil), d.Namespaces...)
	d.Tools.Modules = append([]ModuleRef(nil), d.Tools.Modules...)
	d.Tools.Agents = append([]string(nil), d.Tools.Agents...)
	return d
}
