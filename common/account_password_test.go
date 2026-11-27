package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccountPasswordBlocklistContains3000PasswordsThatMatchTheLengthPolicy(t *testing.T) {
	assert.Equal(t, 3000, len(commonAccountPasswordSet))
	assert.ErrorIs(t, ValidateNewAccountPassword("12345678"), ErrAccountPasswordCommon)
	assert.ErrorIs(t, ValidateNewAccountPassword("PASSWORD123"), ErrAccountPasswordCommon)
	require.NoError(t, ValidateNewAccountPassword("a long private passphrase with emoji 🔒"))
}

func TestHashAccountPasswordRejectsCommonPasswordsButLegacyLoginStillWorks(t *testing.T) {
	hash, err := HashAccountPassword("password123")
	require.ErrorIs(t, err, ErrAccountPasswordCommon)
	assert.Empty(t, hash)

	legacyHash, err := Password2Hash("12345678")
	require.NoError(t, err)
	assert.True(t, ValidatePasswordAndHash("12345678", legacyHash))
}
