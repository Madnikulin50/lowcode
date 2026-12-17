package secrets

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func DalConnectionAAD(id uint64) []byte {
	return []byte("corteza:dal-connection:" + strconv.FormatUint(id, 10))
}

func EncryptDalConnectionDSN(id uint64, dsn string) (string, error) {
	u, pass, err := dsnPassword(dsn)
	if err != nil || u == nil || pass == "" || pass == Mask || IsEncrypted(pass) {
		return dsn, err
	}

	enc, err := encryptWithAAD(DalConnectionAAD(id), pass)
	if err != nil {
		return "", fmt.Errorf("secrets: encrypt DSN password: %w", err)
	}
	u.User = url.UserPassword(u.User.Username(), enc)
	return u.String(), nil
}

func DecryptDalConnectionDSN(id uint64, dsn string) (string, error) {
	u, pass, err := dsnPassword(dsn)
	if err != nil || u == nil || !IsEncrypted(pass) {
		return dsn, err
	}

	dec, err := decryptWithAAD(DalConnectionAAD(id), pass)
	if err != nil {
		return "", fmt.Errorf("secrets: decrypt DSN password: %w", err)
	}
	u.User = url.UserPassword(u.User.Username(), dec)
	return u.String(), nil
}

func MaskDalConnectionDSN(dsn string) string {
	u, pass, err := dsnPassword(dsn)
	if err != nil || u == nil || pass == "" {
		return dsn
	}
	u.User = url.UserPassword(u.User.Username(), Mask)
	return strings.Replace(u.String(), url.PathEscape(Mask), Mask, 1)
}

func KeepOldDalConnectionPassword(newDSN, oldPlainDSN string) string {
	nu, newPass, err := dsnPassword(newDSN)
	if err != nil || nu == nil {
		return newDSN
	}
	_, oldPass, err := dsnPassword(oldPlainDSN)
	if err != nil || oldPass == "" {
		return newDSN
	}
	if newPass == "" || newPass == Mask {
		nu.User = url.UserPassword(nu.User.Username(), oldPass)
		return nu.String()
	}
	return newDSN
}

func dsnPassword(dsn string) (*url.URL, string, error) {
	if dsn == "" {
		return nil, "", nil
	}
	u, err := url.Parse(dsn)
	if err != nil {
		if schemeIdx := strings.Index(dsn, "://"); schemeIdx >= 0 {
			if at := strings.LastIndex(dsn, "@"); at > schemeIdx+3 {
				userinfo := dsn[schemeIdx+3 : at]
				if strings.Contains(userinfo, Mask) {
					escaped := strings.Replace(userinfo, Mask, url.PathEscape(Mask), 1)
					u, err = url.Parse(dsn[:schemeIdx+3] + escaped + dsn[at:])
				}
			}
		}
		if err != nil {
			return nil, "", fmt.Errorf("secrets: parse DSN: %w", err)
		}
	}
	if u.User == nil {
		return nil, "", nil
	}
	pass, _ := u.User.Password()
	return u, pass, nil
}
