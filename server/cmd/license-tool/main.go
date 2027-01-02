// Command license-tool — офлайн-инструмент вендора лицензий
// (contracts/license-token.md §4): keygen, pubkey-ldflags, request-info,
// issue, inspect. Приватный ключ Ed25519 никогда не покидает среду вендора.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	license "github.com/madnikulin50/lowcode/server/pkg/license"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run — факторизованная точка входа (коды выхода: 0 ок, 1 бизнес/крипто/ФС
// ошибка, 2 ошибка использования/парсинга флагов).
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "license-tool: missing subcommand (keygen|pubkey-ldflags|request-info|issue|inspect)")
		return 2
	}

	sub, rest := args[0], args[1:]

	fs := flag.NewFlagSet(sub, flag.ContinueOnError)
	fs.SetOutput(stderr)

	var err error
	switch sub {
	case "keygen":
		err = cmdKeygen(fs, rest, stdout)
	case "pubkey-ldflags":
		err = cmdPubkeyLdflags(fs, rest, stdout)
	case "request-info":
		err = cmdRequestInfo(fs, rest, stdin, stdout, stderr)
	case "issue":
		err = cmdIssue(fs, rest, stdin, stdout, stderr)
	case "inspect":
		err = cmdInspect(fs, rest, stdin, stdout)
	default:
		fmt.Fprintf(stderr, "license-tool: unknown subcommand %q\n", sub)
		return 2
	}

	if err == flag.ErrHelp {
		return 2
	}
	if err != nil {
		if ee, ok := err.(*exitError); ok {
			if ee.msg != "" {
				fmt.Fprintf(stderr, "license-tool: %s\n", ee.msg)
			}
			return ee.code
		}
		fmt.Fprintf(stderr, "license-tool: %v\n", err)
		return 1
	}
	return 0
}

type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func usageErr(format string, a ...any) error {
	return &exitError{code: 2, msg: fmt.Sprintf(format, a...)}
}

// readInputArg разбирает правило @file / "-" (stdin) / литерал.
func readInputArg(v string, stdin io.Reader, maxBytes int64) (string, error) {
	switch {
	case v == "-":
		b, err := io.ReadAll(io.LimitReader(stdin, maxBytes+1))
		if err != nil {
			return "", err
		}
		if int64(len(b)) > maxBytes {
			return "", fmt.Errorf("stdin input exceeds %d bytes", maxBytes)
		}
		return strings.TrimSpace(string(b)), nil
	case strings.HasPrefix(v, "@"):
		b, err := os.ReadFile(v[1:])
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	default:
		return v, nil
	}
}

// kidFor вычисляет детерминированный kid ("k" + 15 hex) из публичного ключа.
func kidFor(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return "k" + hex.EncodeToString(sum[:])[:15]
}

func cmdKeygen(fs *flag.FlagSet, args []string, stdout io.Writer) error {
	privPath := fs.String("private", "", "path to write PKCS#8 PEM private key (0600)")
	pubPath := fs.String("public", "", "path to write PKIX PEM public key (0644)")
	if err := fs.Parse(args); err != nil {
		return usageErr("%v", err)
	}
	if *privPath == "" || *pubPath == "" {
		return usageErr("keygen requires --private and --public")
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}

	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}

	kid := kidFor(pub)

	// Запись без перезаписи; при рассогласовании второго файла — очистка сироты.
	privOk, err := writeFileNoOverwrite(*privPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}), 0o600)
	if err != nil {
		return err
	}
	pubOk, err := writeFileNoOverwrite(*pubPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), 0o644)
	if err != nil {
		if privOk {
			_ = os.Remove(*privPath)
		}
		return err
	}
	if !privOk || !pubOk {
		return fmt.Errorf("refusing to overwrite existing key file")
	}

	vkB64 := map[string]string{kid: base64.StdEncoding.EncodeToString(pub)}
	vkJSON, _ := json.Marshal(vkB64)
	vk := base64.StdEncoding.EncodeToString(vkJSON)

	out := map[string]string{
		"kid":                 kid,
		"publicKeyBase64":     base64.StdEncoding.EncodeToString(pub),
		"vendorPublicKeysB64": vk,
	}
	b, _ := json.Marshal(out)
	fmt.Fprintln(stdout, string(b))
	return nil
}

// writeFileNoOverwrite пишет файл O_EXCL; вернёт created=false, если файл был.
func writeFileNoOverwrite(path string, content []byte, perm os.FileMode) (created bool, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		if os.IsExist(err) {
			return false, nil
		}
		return false, err
	}
	if _, err = f.Write(content); err != nil {
		_ = f.Close()
		return false, err
	}
	return true, f.Close()
}

func parsePublicPEM(path string) (ed25519.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("invalid PEM public key")
	}
	key, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not an ed25519 public key")
	}
	return pub, nil
}

func parsePrivatePEM(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("invalid PEM private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not an ed25519 private key")
	}
	return priv, nil
}

type pairFlag map[string]string

func (p pairFlag) String() string { return "" }
func (p pairFlag) Set(v string) error {
	k, val, ok := strings.Cut(v, "=")
	if !ok || k == "" {
		return fmt.Errorf("--pair must be kid=path")
	}
	if _, dup := p[k]; dup {
		return fmt.Errorf("duplicate pair kid %q", k)
	}
	p[k] = val
	return nil
}

func cmdPubkeyLdflags(fs *flag.FlagSet, args []string, stdout io.Writer) error {
	var pairs pairFlag = map[string]string{}
	fs.Var(pairs, "pair", "kid=public.pem (repeatable)")
	kid := fs.String("kid", "", "single kid for --public form")
	pubPath := fs.String("public", "", "single public key PEM path")
	if err := fs.Parse(args); err != nil {
		return usageErr("%v", err)
	}

	if len(pairs) > 0 {
		if *kid != "" || *pubPath != "" {
			return usageErr("--pair cannot be combined with --kid/--public")
		}
		if len(pairs) == 0 || len(pairs) > 32 {
			return usageErr("expected 1..32 --pair entries")
		}
	} else {
		if *kid == "" || *pubPath == "" {
			return usageErr("pubkey-ldflags requires --pair kid=path... or --kid with --public")
		}
		pairs[*kid] = *pubPath
	}

	m := map[string]string{}
	for k, p := range pairs {
		pub, err := parsePublicPEM(p)
		if err != nil {
			return fmt.Errorf("pair %s: %w", k, err)
		}
		m[k] = base64.StdEncoding.EncodeToString(pub)
	}

	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(b))
	return nil
}

func cmdRequestInfo(fs *flag.FlagSet, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	reqArg := fs.String("request", "", "LICREQ1 string, @file or - (stdin)")
	if err := fs.Parse(args); err != nil {
		return usageErr("%v", err)
	}
	if *reqArg == "" {
		return usageErr("request-info requires --request")
	}

	raw, err := readInputArg(*reqArg, stdin, 1<<20)
	if err != nil {
		return err
	}
	req, err := license.ParseLicenseRequest(raw)
	if err != nil {
		return err
	}

	out := map[string]any{
		"v":                        req.V,
		"product":                  req.Product,
		"mode":                     req.Mode,
		"source":                   req.Source,
		"fingerprint":              req.Fingerprint,
		"generatedAt":              req.GeneratedAt,
		"requiresSourceWarningAck": req.WarningCode != "",
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Fprintln(stdout, string(b))

	if req.WarningCode != "" {
		fmt.Fprintf(stderr, "warning: %s\n", req.WarningCode)
	}
	return nil
}
