package agent

import "github.com/madnikulin50/lowcode/agents/sdk"

func field(key, widget, label string, extra ...func(*sdk.Field)) sdk.Field {
	out := sdk.Field{Key: key, Widget: widget, Label: label}
	for _, fn := range extra {
		fn(&out)
	}
	return out
}

func req(f *sdk.Field)  { f.Required = true }
func tmpl(f *sdk.Field) { f.Template = true }

// Components — дескрипторы узлов палитры rule chain (ТЗ §5.3).
func Components() []sdk.Component {
	return []sdk.Component{
		sdk.Desc{D: sdk.Descriptor{
			Type: "bv/system-test", Label: "BV: проверить подключение", Description: "Проверить доступность системы РК / хранилища и инфраструктуру проверок",
			Category: sdk.CategoryAction, Execution: sdk.ExecRemote, Async: false,
			Service: "backup-verify", Operation: "system-test",
			ConfigFields: []sdk.Field{
				field("systemID", "string", "System ID (пусто = инфраструктура)", tmpl),
				field("accessMode", "string", "Режим: api | storage", tmpl),
			},
		}},
		sdk.Desc{D: sdk.Descriptor{
			Type: "bv/discover", Label: "BV: discovery", Description: "Синхронизировать объекты защиты и снапшоты из системы РК",
			Category: sdk.CategoryAction, Execution: sdk.ExecRemote, Async: true,
			Service: "backup-verify", Operation: "discover",
			ConfigFields: []sdk.Field{
				field("systemID", "string", "System ID", req, tmpl),
				field("accessMode", "string", "Режим: api | storage (пусто = из настроек)", tmpl),
			},
		}},
		sdk.Desc{D: sdk.Descriptor{
			Type: "bv/check", Label: "BV: контент-проверка", Description: "АВ + детект шифровальщиков + корректность документов/дампов внутри копии",
			Category: sdk.CategoryAction, Execution: sdk.ExecRemote, Async: true,
			Service: "backup-verify", Operation: "check",
			ConfigFields: []sdk.Field{
				field("objectID", "string", "Object ID", req, tmpl),
				field("snapshotID", "string", "Snapshot ID (пусто = последний)", tmpl),
				field("scenarioID", "string", "Сценарий (пусто = по умолчанию)", tmpl),
				field("profile", "string", "Профиль: quick | full", tmpl),
				field("accessMode", "string", "Режим: api | storage (пусто = из настроек)", tmpl),
			},
		}},
		sdk.Desc{D: sdk.Descriptor{
			Type: "bv/drill", Label: "BV: киберучение", Description: "Восстановление объекта в изолированной песочнице и проверка работоспособности (RTO)",
			Category: sdk.CategoryAction, Execution: sdk.ExecRemote, Async: true,
			Service: "backup-verify", Operation: "drill",
			ConfigFields: []sdk.Field{
				field("objectID", "string", "Object ID", req, tmpl),
				field("snapshotID", "string", "Snapshot ID (пусто = последний)", tmpl),
				field("scenarioID", "string", "Сценарий учения (пусто = по умолчанию)", tmpl),
				field("sandbox", "string", "Песочница: container (фаза 1)", tmpl),
			},
		}},
		sdk.Desc{D: sdk.Descriptor{
			Type: "bv/canary", Label: "BV: канарейки", Description: "Сверка контрольных меток объекта с эталоном (sha256)",
			Category: sdk.CategoryAction, Execution: sdk.ExecRemote, Async: true,
			Service: "backup-verify", Operation: "canary",
			ConfigFields: []sdk.Field{
				field("objectID", "string", "Object ID", req, tmpl),
				field("snapshotID", "string", "Snapshot ID (пусто = последний)", tmpl),
			},
		}},
		sdk.Desc{D: sdk.Descriptor{
			Type: "bv/due", Label: "BV: due", Description: "Объекты, у которых по расписанию пора проверка/учение (read-only; запускает цепочка)",
			Category: sdk.CategoryAction, Execution: sdk.ExecRemote, Async: false,
			Service: "backup-verify", Operation: "due",
		}},
	}
}
