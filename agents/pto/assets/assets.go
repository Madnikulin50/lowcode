// Package assets — неизменяемые артефакты обработчика (методология, шаблоны
// расчёта, контракты), встроенные в бинарь агента.
package assets

import "embed"

//go:embed methodology calculation_templates config
var FS embed.FS
