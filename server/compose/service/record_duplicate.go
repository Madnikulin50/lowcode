package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
)

const (
	// duplicateCopySuffix — суффикс значений уникальных полей копии (FR-010).
	duplicateCopySuffix = " (копия)"

	// duplicateUniqueRetryLimit — предел попыток подобрать уникальное
	// значение с порядковым номером, прежде чем вернуть ошибку валидации.
	duplicateUniqueRetryLimit = 100
)

// duplicateFileRef — вложение исходной записи, которое нужно скопировать
// второй фазой (FR-011): значение File-поля нельзя переносить напрямую,
// т.к. вложение жёстко привязано к recordID.
type duplicateFileRef struct {
	fieldName string
	place     uint
	attachID  uint64
}

// Duplicate создаёт копию записи recordID модуля со всеми пользовательскими
// значениями полей (FR-001, FR-004). Системные атрибуты (ID, владелец, даты)
// проставляются заново внутри Create. Чтение исходной записи и создание копии
// идут через штатные FindByID/Create, поэтому права на чтение и создание,
// валидация, ревизии, инвалидация кэша и actionlog работают как при обычном
// создании записи (FR-005, FR-007, FR-008).
//
// Возвращает запись с plaintext-значениями, как весь сервисный слой;
// поверхности (чат, MCP) обязаны маскировать Secret-поля через
// MaskRecordSecrets перед ответом (FR-006). warnings перечисляет файлы,
// которые не удалось скопировать, — запись при этом создана (FR-011).
func (svc record) Duplicate(ctx context.Context, namespaceID, moduleID, recordID uint64) (rec *types.Record, warnings []string, dd *types.RecordValueErrorSet, err error) {
	_, m, err := loadModuleCombo(ctx, svc.store, namespaceID, moduleID)
	if err != nil {
		return nil, nil, nil, err
	}

	if m.Config.Records.ReadOnly {
		return nil, nil, nil, fmt.Errorf("module '%s' is read-only", m.Name)
	}

	src, _, err := svc.FindByID(ctx, namespaceID, moduleID, recordID)
	if err != nil {
		return nil, nil, nil, err
	}

	var (
		values   = make(types.RecordValueSet, 0, len(src.Values))
		fileRefs = make([]duplicateFileRef, 0)
		unique   = make(map[string]string)
	)

	for _, v := range src.Values {
		f := m.Fields.FindByName(v.Name)
		if f == nil {
			// значение поля, которого больше нет в модуле, не переносим
			continue
		}

		if f.Kind == "File" {
			attachID := v.Ref
			if attachID == 0 {
				attachID, _ = strconv.ParseUint(v.Value, 10, 64)
			}
			if attachID > 0 {
				fileRefs = append(fileRefs, duplicateFileRef{fieldName: v.Name, place: v.Place, attachID: attachID})
			}
			continue
		}

		nv := &types.RecordValue{Name: v.Name, Value: v.Value, Ref: v.Ref, Place: v.Place}
		// суффикс имеет смысл только для значимых (не ссылочных) полей:
		// Record/User-refs суффиксировать нельзя — их коллизия уникальности
		// честно вернётся ошибкой валидации
		if f.Options.IsUnique() && !f.IsRef() && nv.Value != "" {
			unique[v.Name] = nv.Value
		}
		values = append(values, nv)
	}

	rec, dd, err = svc.createDuplicateWithUniqueRetry(ctx, namespaceID, moduleID, values, unique)
	if err != nil || (dd != nil && !dd.IsValid()) {
		return rec, nil, dd, err
	}

	if len(fileRefs) > 0 {
		warnings, err = svc.duplicateRecordFiles(ctx, namespaceID, m, rec, fileRefs)
	}

	return rec, warnings, dd, err
}

// createDuplicateWithUniqueRetry создаёт копию, при ошибке уникальности
// (duplicateValue) увеличивая суффикс уникальных полей, пока значения не
// станут уникальными (FR-010).
func (svc record) createDuplicateWithUniqueRetry(ctx context.Context, namespaceID, moduleID uint64, values types.RecordValueSet, unique map[string]string) (rec *types.Record, dd *types.RecordValueErrorSet, err error) {
	newRec := &types.Record{NamespaceID: namespaceID, ModuleID: moduleID, Values: values}

	for attempt := 0; ; attempt++ {
		for name, orig := range unique {
			if v := values.Get(name, 0); v != nil {
				v.Value = duplicateUniqueValue(orig, attempt)
			}
		}

		rec, dd, err = svc.Create(ctx, newRec)
		if err == nil || attempt >= duplicateUniqueRetryLimit-1 {
			return rec, dd, err
		}

		dupFields := duplicateValueFields(err, dd)
		if len(dupFields) == 0 && errors.Is(err, store.ErrNotUnique) {
			// уникальность обеспечена constraint'ом на уровне БД (DAL-индекс):
			// поле из ошибки не видно — увеличиваем суффиксы всех уникальных полей
			for name := range unique {
				dupFields[name] = true
			}
		}
		if len(dupFields) == 0 {
			return rec, dd, err
		}

		for name := range dupFields {
			if _, ok := unique[name]; !ok {
				// конфликт не по уникальному полю копии — retry бессмысленен
				return rec, dd, err
			}
		}
	}
}

// duplicateUniqueValue — значение уникального поля для попытки attempt:
// « (копия)», затем « (копия 2)», « (копия 3)» и т.д.
func duplicateUniqueValue(orig string, attempt int) string {
	if attempt <= 0 {
		return orig + duplicateCopySuffix
	}
	return fmt.Sprintf("%s%s %d)", orig, strings.TrimSuffix(duplicateCopySuffix, ")"), attempt+1)
}

// duplicateValueFields собирает имена полей с ошибкой duplicateValue из
// результата Create: предупреждения dup-detection (dd) и ошибки валидации,
// обёрнутые в err (RecordErrValueInput).
func duplicateValueFields(err error, dd *types.RecordValueErrorSet) map[string]bool {
	out := map[string]bool{}
	collect := func(set *types.RecordValueErrorSet) {
		if set == nil {
			return
		}
		for _, e := range set.Set {
			if e.Kind != "duplicateValue" {
				continue
			}
			if name, ok := e.Meta["field"].(string); ok {
				out[name] = true
			}
		}
	}

	collect(dd)
	var rve *types.RecordValueErrorSet
	if errors.As(err, &rve) {
		collect(rve)
	}
	return out
}

// duplicateRecordFiles копирует вложения исходной записи в новые вложения
// копии и проставляет их ID в значения File-полей (FR-011). Ошибки отдельных
// файлов собираются в warnings и не откатывают запись.
func (svc record) duplicateRecordFiles(ctx context.Context, namespaceID uint64, m *types.Module, rec *types.Record, refs []duplicateFileRef) (warnings []string, err error) {
	if DefaultAttachment == nil {
		for _, ref := range refs {
			warnings = append(warnings, fmt.Sprintf("file attachment %d was not copied: attachment service unavailable", ref.attachID))
		}
		return warnings, nil
	}

	changed := false
	for _, ref := range refs {
		att, aerr := DefaultAttachment.FindByID(ctx, namespaceID, ref.attachID)
		if aerr != nil {
			warnings = append(warnings, fmt.Sprintf("file attachment %d was not copied: %v", ref.attachID, aerr))
			continue
		}

		rc, aerr := DefaultAttachment.OpenOriginal(att)
		if aerr != nil {
			warnings = append(warnings, fmt.Sprintf("file '%s' was not copied: %v", att.Name, aerr))
			continue
		}

		newAtt, aerr := DefaultAttachment.CreateRecordAttachment(ctx, namespaceID, att.Name, att.Meta.Original.Size, rc, m.ID, rec.ID, ref.fieldName)
		_ = rc.Close()
		if aerr != nil {
			warnings = append(warnings, fmt.Sprintf("file '%s' was not copied: %v", att.Name, aerr))
			continue
		}

		rec.Values = append(rec.Values, &types.RecordValue{
			Name:  ref.fieldName,
			Value: strconv.FormatUint(newAtt.ID, 10),
			Ref:   newAtt.ID,
			Place: ref.place,
		})
		changed = true
	}

	if changed {
		_, _, err = svc.Update(ctx, rec)
	}

	return warnings, err
}

// MaskRecordSecrets возвращает копию записи, в которой значения Secret-полей
// заменены маской (FR-006). Используется поверхностями (чат, MCP) перед
// ответом; plaintext сервисного слоя наружу не уходит.
func MaskRecordSecrets(m *types.Module, rec *types.Record) *types.Record {
	if m == nil || rec == nil {
		return rec
	}

	out := *rec
	out.Values = make(types.RecordValueSet, 0, len(rec.Values))
	for _, v := range rec.Values {
		nv := *v
		if f := m.Fields.FindByName(v.Name); f != nil && f.Kind == "Secret" && nv.Value != "" {
			nv.Value = secrets.Mask
		}
		out.Values = append(out.Values, &nv)
	}
	return &out
}
