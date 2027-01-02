package main

// Выпуск и перевыпуск лицензий (contracts/license-token.md §4.4).
// Наследование через --previous: привязка/сроки/квоты/гранты сохраняются,
// revision растёт; откат revision отклоняется до подписи.

import (
	"crypto/ed25519"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	license "github.com/madnikulin50/lowcode/server/pkg/license"
)

type agentFlag map[string][]string

func (a agentFlag) String() string { return "" }
func (a agentFlag) Set(v string) error {
	h, slugs, ok := strings.Cut(v, "=")
	if !ok || h == "" {
		return fmt.Errorf("--agent must be handle=slug1,slug2 or handle=*")
	}
	if _, dup := a[h]; dup {
		return fmt.Errorf("duplicate --agent handle %q", h)
	}
	if slugs == "*" {
		a[h] = []string{"*"}
		return nil
	}
	list := strings.Split(slugs, ",")
	a[h] = list
	return nil
}

// visited reports whether the flag was explicitly passed.
func visited(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func cmdIssue(fs *flag.FlagSet, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	privPath := fs.String("private", "", "PKCS#8 PEM private key path")
	reqArg := fs.String("request", "", "LICREQ1 string, @file or - (stdin)")
	prevArg := fs.String("previous", "", "previous .lic token: string, @file or - (stdin)")
	mode := fs.String("mode", "", "binding mode: host|container")
	source := fs.String("source", "", "binding source")
	fingerprint := fs.String("fingerprint", "", "binding fingerprint sha256:<64hex>")
	serial := fs.String("serial", "", "serial LIC-XXXX-XXXX-XXXX (generated if empty without --previous)")
	licenseID := fs.String("license-id", "", "licenseId UUID (generated if empty without --previous)")
	revision := fs.Uint64("revision", 0, "explicit revision (default prev+1 or 1)")
	customer := fs.String("customer", "", "customer name (inherited from --previous)")
	days := fs.Int("days", -1, "term in days from notBefore")
	expiresAt := fs.String("expires-at", "", "explicit expiresAt RFC3339")
	perpetual := fs.Bool("perpetual", false, "no expiry")
	notBefore := fs.String("not-before", "", "explicit notBefore RFC3339 (default now)")
	graceHours := fs.Int("grace-hours", -1, "grace hours 0..720 (default 72)")
	maxNamespaces := fs.Int64("max-namespaces", -1, "namespace slot limit 0..1000000")
	unlimited := fs.Bool("unlimited-namespaces", false, "no namespace limit (JSON null)")
	namespaceSlugs := fs.String("namespace-slugs", "", "comma-separated allowed slugs (empty = any)")
	var agents agentFlag = map[string][]string{}
	fs.Var(agents, "agent", "handle=slug1,slug2 or handle=* (repeatable)")
	agentsJSON := fs.String("agents-json", "", "JSON map of agent grants (conflicts with --agent)")
	allowWarning := fs.Bool("allow-source-warning", false, "allow issue with source warningCode")
	out := fs.String("out", "", "output .lic path or - for stdout")
	ledger := fs.String("ledger", "", "ledger JSONL path (appended)")
	force := fs.Bool("force", false, "overwrite existing --out file")
	if err := fs.Parse(args); err != nil {
		return usageErr("%v", err)
	}

	if *privPath == "" || *out == "" {
		return usageErr("issue requires --private and --out")
	}
	if *reqArg != "" && (*mode != "" || *source != "" || *fingerprint != "") {
		return usageErr("--request cannot be combined with --mode/--source/--fingerprint")
	}
	if *reqArg == "" && *prevArg == "" && (*mode == "" || *source == "" || *fingerprint == "") {
		return usageErr("issue requires either --request or --mode/--source/--fingerprint")
	}
	if *days >= 0 && (*expiresAt != "" || *perpetual) ||
		(*expiresAt != "" && *perpetual) {
		return usageErr("exactly one of --days/--expires-at/--perpetual")
	}
	if *maxNamespaces >= 0 && *unlimited {
		return usageErr("--max-namespaces conflicts with --unlimited-namespaces")
	}
	if *days == 0 || *days > 36500 {
		return usageErr("--days must be 1..36500")
	}
	if *maxNamespaces > 1_000_000 {
		return usageErr("--max-namespaces out of range")
	}

	priv, err := parsePrivatePEM(*privPath)
	if err != nil {
		return err
	}

	now := time.Now().UTC()

	// Базовые claims.
	claims := license.Claims{V: 1}

	// Прежний токен (перевыпуск).
	var prev *license.ParsedToken
	if *prevArg != "" {
		if *serial != "" || *licenseID != "" {
			return usageErr("--serial/--license-id cannot be combined with --previous")
		}
		rawPrev, err := readInputArg(*prevArg, stdin, 1<<20)
		if err != nil {
			return err
		}
		if strings.HasPrefix(*prevArg, "LIC1.") && !strings.Contains(*prevArg, "@") {
			// литерал — ок
		} else if !strings.HasPrefix(rawPrev, "LIC1.") && !strings.HasPrefix(*prevArg, "LIC1.") {
			return usageErr("previous token: use @path for files or pass the LIC1... literal")
		}
		prev, err = verifyWithOwnKey(rawPrev, priv)
		if err != nil {
			return err
		}
		claims = prev.Claims
		if *revision != 0 {
			if *revision <= prev.Claims.Revision {
				return &exitError{code: 1, msg: fmt.Sprintf("%s: revision %d <= previous %d", license.CodeRevisionRollback, *revision, prev.Claims.Revision)}
			}
			claims.Revision = *revision
		} else {
			claims.Revision = prev.Claims.Revision + 1
		}
	}

	if prev == nil {
		if *revision != 0 {
			claims.Revision = *revision
		} else {
			claims.Revision = 1
		}
	}
	// Код запроса: привязка из LICREQ1.
	var warningCode string
	if *reqArg != "" {
		rawReq, err := readInputArg(*reqArg, stdin, 1<<20)
		if err != nil {
			return err
		}
		req, err := license.ParseLicenseRequest(rawReq)
		if err != nil {
			return err
		}
		claims.Binding = license.Binding{Mode: req.Mode, Source: req.Source, Hash: req.Fingerprint}
		warningCode = req.WarningCode
	} else if prev == nil {
		claims.Binding = license.Binding{Mode: *mode, Source: *source, Hash: *fingerprint}
	}
	// С --previous без --request привязка наследуется (claims уже заполнен).

	if *serial != "" {
		claims.Serial = *serial
	} else if prev == nil {
		s, err := generateSerial()
		if err != nil {
			return err
		}
		claims.Serial = s
	}

	if *licenseID != "" {
		id, err := normalizeLicenseID(*licenseID)
		if err != nil {
			return err
		}
		claims.LicenseID = id
	} else if prev == nil {
		id, err := newLicenseID()
		if err != nil {
			return err
		}
		claims.LicenseID = id
	}

	if visited(fs, "customer") {
		claims.Customer = *customer
	}

	// Сроки.
	if prev == nil {
		if *days < 0 && *expiresAt == "" && !*perpetual {
			return usageErr("exactly one of --days/--expires-at/--perpetual is required")
		}
	}
	nb := now
	if *notBefore != "" {
		t, err := parseRFC3339(*notBefore)
		if err != nil {
			return fmt.Errorf("--not-before: %w", err)
		}
		nb = t
	}
	switch {
	case *days > 0:
		claims.NotBefore = nb.Format(time.RFC3339)
		claims.ExpiresAt = nb.Add(time.Duration(*days) * 24 * time.Hour).Format(time.RFC3339)
	case *expiresAt != "":
		t, err := parseRFC3339(*expiresAt)
		if err != nil {
			return fmt.Errorf("--expires-at: %w", err)
		}
		claims.NotBefore = nb.Format(time.RFC3339)
		claims.ExpiresAt = t.Format(time.RFC3339)
	case *perpetual:
		claims.NotBefore = nb.Format(time.RFC3339)
		claims.ExpiresAt = ""
	case prev != nil:
		// Наследуем сроки прежнего токена.
	default:
		return usageErr("exactly one of --days/--expires-at/--perpetual is required")
	}
	_ = nb

	if prev == nil {
		claims.IssuedAt = now.Format(time.RFC3339)
		if claims.NotBefore == "" {
			claims.NotBefore = claims.IssuedAt
		}
		if *graceHours >= 0 {
			claims.GraceHours = *graceHours
		} else {
			claims.GraceHours = 72
		}
	} else {
		if visited(fs, "not-before") || *days > 0 || *expiresAt != "" || *perpetual {
			// Новый срок: при явном сроке notBefore уже обновлён выше.
			if *days > 0 {
				claims.NotBefore = now.Format(time.RFC3339)
				claims.ExpiresAt = now.Add(time.Duration(*days) * 24 * time.Hour).Format(time.RFC3339)
			}
		}
		if *graceHours >= 0 {
			claims.GraceHours = *graceHours
		}
		// issuedAt неизменен при перевыпуске.
	}

	// Квоты.
	if *unlimited {
		claims.MaxNamespaces = nil
	} else if *maxNamespaces >= 0 {
		v := uint64(*maxNamespaces)
		claims.MaxNamespaces = &v
	} else if prev == nil {
		return usageErr("exactly one of --max-namespaces/--unlimited-namespaces is required")
	}

	if visited(fs, "namespace-slugs") {
		if *namespaceSlugs == "" {
			claims.NamespaceSlugs = nil
		} else {
			claims.NamespaceSlugs = strings.Split(*namespaceSlugs, ",")
		}
	}

	if *agentsJSON != "" {
		if visited(fs, "agent") {
			return usageErr("--agents-json conflicts with --agent")
		}
		var m map[string][]string
		if err := json.Unmarshal([]byte(*agentsJSON), &m); err != nil {
			return fmt.Errorf("--agents-json: %w", err)
		}
		claims.Agents = m
	} else if visited(fs, "agent") {
		cp := make(map[string][]string, len(agents))
		for k, v := range agents {
			vv := make([]string, len(v))
			copy(vv, v)
			cp[k] = vv
		}
		claims.Agents = cp
	} else if prev == nil {
		claims.Agents = nil
	}

	if err := claims.Validate(); err != nil {
		return err
	}

	// Предупреждение источника требует явного подтверждения.
	if warningCode != "" && !*allowWarning {
		return fmt.Errorf("request warningCode %q: pass --allow-source-warning to issue", warningCode)
	}

	kid := kidFor(priv.Public().(ed25519.PublicKey))
	token, err := license.IssueToken(claims, kid, priv)
	if err != nil {
		return err
	}

	pt, err := license.NewVerifier(map[string]ed25519.PublicKey{kid: priv.Public().(ed25519.PublicKey)}).ParseAndVerify(token)
	if err != nil {
		return err
	}

	// Ledger до записи .lic: если ledger недоступен — ничего не создаём.
	if *ledger != "" {
		if err := appendLedger(*ledger, claims, kid, pt.TokenSHA256, *out); err != nil {
			return err
		}
	}

	if *out == "-" {
		fmt.Fprintln(stdout, token)
		fmt.Fprintf(stderr, "issued serial=%s licenseId=%s revision=%d kid=%s\n", claims.Serial, claims.LicenseID, claims.Revision, kid)
		return nil
	}

	if err := writeLicenseFile(*out, []byte(token+"\n"), *force); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "issued serial=%s licenseId=%s revision=%d kid=%s out=%s\n", claims.Serial, claims.LicenseID, claims.Revision, kid, *out)
	return nil
}

// verifyWithOwnKey проверяет прежний токен ровно тем ключом, которым
// подписываем перевыпуск (защита от подмены previous).
func verifyWithOwnKey(raw string, priv ed25519.PrivateKey) (*license.ParsedToken, error) {
	pub := priv.Public().(ed25519.PublicKey)
	// kid из сырого токена.
	parts := strings.Split(strings.Join(strings.Fields(raw), ""), ".")
	if len(parts) != 4 {
		return nil, fmt.Errorf("previous token: invalid format")
	}
	pt, err := license.NewVerifier(map[string]ed25519.PublicKey{parts[1]: pub}).ParseAndVerify(raw)
	if err != nil {
		return nil, fmt.Errorf("previous token: %w", err)
	}
	return pt, nil
}

func appendLedger(path string, claims license.Claims, kid, tokenSHA256, out string) error {
	rec := map[string]any{
		"issuedAt":      time.Now().UTC().Format(time.RFC3339),
		"serial":        claims.Serial,
		"licenseId":     claims.LicenseID,
		"revision":      claims.Revision,
		"kid":           kid,
		"customer":      claims.Customer,
		"expiresAt":     claims.ExpiresAt,
		"binding":       claims.Binding,
		"maxNamespaces": claims.MaxNamespaces,
		"graceHours":    claims.GraceHours,
		"tokenSHA256":   tokenSHA256,
		"out":           out,
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("ledger: %w", err)
	}
	return f.Close()
}

// writeLicenseFile атомарно пишет .lic (tmp в том же каталоге → rename);
// без --force существующий файл — ошибка.
func writeLicenseFile(path string, content []byte, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("refusing to overwrite %s (pass --force)", path)
		}
	}

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".lic-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func parseRFC3339(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}
