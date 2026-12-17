package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func dalTestKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(b)
}

func TestDalConnectionDSNEncryption(t *testing.T) {
	req := require.New(t)
	req.NoError(SetKeysForTest([]string{dalTestKey(t)}))
	defer SetKeysForTest(nil)

	const id uint64 = 42
	dsn := "clickhouse://default:s3cr3t%40pass@clickhouse:9000/syslog?dial_timeout=5s"

	enc, err := EncryptDalConnectionDSN(id, dsn)
	req.NoError(err)
	req.NotEqual(dsn, enc)
	req.NotContains(enc, "s3cr3t")
	req.Contains(enc, "enc1.")

	dec, err := DecryptDalConnectionDSN(id, enc)
	req.NoError(err)
	req.Equal(dsn, dec)

	_, err = DecryptDalConnectionDSN(43, enc)
	req.Error(err, "AAD must bind ciphertext to connection ID")

	masked := MaskDalConnectionDSN(enc)
	req.Contains(masked, Mask)
	req.NotContains(masked, "enc1.")
	req.NotContains(masked, "s3cr3t")

	kept := KeepOldDalConnectionPassword("clickhouse://default:"+Mask+"@clickhouse:9000/syslog?dial_timeout=5s", dsn)
	req.Equal(dsn, kept)

	keptEmpty := KeepOldDalConnectionPassword("clickhouse://default@clickhouse:9000/syslog?dial_timeout=5s", dsn)
	req.Equal(dsn, keptEmpty)

	newPass := KeepOldDalConnectionPassword("clickhouse://default:newpass@clickhouse:9000/syslog", dsn)
	req.Contains(newPass, "newpass")
}

func TestDalConnectionDSNEdgeCases(t *testing.T) {
	req := require.New(t)
	req.NoError(SetKeysForTest(nil))

	_, err := EncryptDalConnectionDSN(1, "clickhouse://default:pw@ch:9000/db")
	req.Error(err, "password without SECRET_FIELD_KEY must fail")

	plain, err := EncryptDalConnectionDSN(1, "clickhouse://default@ch:9000/db")
	req.NoError(err)
	req.Equal("clickhouse://default@ch:9000/db", plain)

	legacy, err := DecryptDalConnectionDSN(1, "clickhouse://default:oldpw@ch:9000/db")
	req.NoError(err)
	req.Equal("clickhouse://default:oldpw@ch:9000/db", legacy)

	req.NoError(SetKeysForTest([]string{dalTestKey(t)}))
	defer SetKeysForTest(nil)

	enc, err := EncryptDalConnectionDSN(1, "clickhouse://default:pw@ch:9000/db")
	req.NoError(err)
	again, err := EncryptDalConnectionDSN(1, enc)
	req.NoError(err)
	req.Equal(enc, again, "already encrypted password must not be encrypted twice")
	req.True(strings.Contains(again, "enc1."))
}
