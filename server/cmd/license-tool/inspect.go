package main

// inspect — проверка токена без закрытого ключа (contracts/license-token.md
// §4.5): schemaValid всегда, verified — только с --pubkey. kid в токене может
// не совпадать с именем ключа — верификация идёт ключом (§4.5).

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	license "github.com/madnikulin50/lowcode/server/pkg/license"
)

func cmdInspect(fs *flag.FlagSet, args []string, stdin io.Reader, stdout io.Writer) error {
	inArg := fs.String("in", "", "token: LIC1 literal, @file, existing path or - (stdin)")
	pubArg := fs.String("pubkey", "", "public key PEM for signature verification")
	if err := fs.Parse(args); err != nil {
		return usageErr("%v", err)
	}
	if *inArg == "" {
		return usageErr("inspect requires --in")
	}

	var raw string
	switch {
	case *inArg == "-":
		b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
		if err != nil {
			return err
		}
		raw = strings.TrimSpace(string(b))
	case strings.HasPrefix(*inArg, "@"):
		b, err := os.ReadFile((*inArg)[1:])
		if err != nil {
			return err
		}
		raw = strings.TrimSpace(string(b))
	case strings.HasPrefix(*inArg, "LIC1."):
		raw = *inArg
	default:
		if _, err := os.Stat(*inArg); err != nil {
			return fmt.Errorf("file not found: %s", *inArg)
		}
		b, err := os.ReadFile(*inArg)
		if err != nil {
			return err
		}
		raw = strings.TrimSpace(string(b))
	}

	rep := map[string]any{
		"verified":         false,
		"signatureChecked": false,
		"schemaValid":      false,
	}

	normalized := strings.Join(strings.Fields(raw), "")
	parts := strings.Split(normalized, ".")

	schemaValid := false
	var claims license.Claims
	if len(parts) == 4 && parts[0] == "LIC1" {
		if payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[2]); err == nil {
			var c license.Claims
			if json.Unmarshal(payload, &c) == nil && c.Validate() == nil {
				schemaValid = true
				claims = c
			}
		}
	}
	rep["schemaValid"] = schemaValid
	if schemaValid {
		rep["claims"] = claims
		sum := sha256.Sum256([]byte(normalized))
		rep["tokenSHA256"] = hex.EncodeToString(sum[:])
	}

	if *pubArg != "" {
		pub, err := parsePublicPEM(*pubArg)
		if err != nil {
			return err
		}
		rep["signatureChecked"] = true
		if len(parts) == 4 && parts[1] != "" {
			if pt, err := license.NewVerifier(map[string]ed25519.PublicKey{parts[1]: pub}).ParseAndVerify(raw); err == nil {
				rep["verified"] = true
				rep["tokenSHA256"] = pt.TokenSHA256
			}
		}
	}

	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, string(b))

	if rep["verified"] == true {
		return nil
	}
	if schemaValid && *pubArg == "" {
		return nil
	}
	return &exitError{code: 1, msg: "not verified"}
}
