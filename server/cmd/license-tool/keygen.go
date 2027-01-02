package main

// Генерация серийного номера и licenseId для выпуска без --previous.

import (
	"crypto/rand"
	"fmt"

	"github.com/google/uuid"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// generateSerial генерирует LIC-XXXX-XXXX-XXXX из Crockford-алфавита
// (12 случайных символов в трёх группах по 4; префикс LIC- фиксирован).
func generateSerial() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var groups [3][4]byte
	for i := 0; i < 12; i++ {
		groups[i/4][i%4] = crockford[raw[i]%32]
	}
	return fmt.Sprintf("LIC-%s-%s-%s", groups[0], groups[1], groups[2]), nil
}

// newLicenseID генерирует случайный UUID v4 в канонической форме.
func newLicenseID() (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// normalizeLicenseID приводит UUID к канонической lower-case форме.
func normalizeLicenseID(s string) (string, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid --license-id: %w", err)
	}
	return id.String(), nil
}
