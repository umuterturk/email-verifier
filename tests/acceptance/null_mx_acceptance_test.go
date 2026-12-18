package acceptance

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"emailvalidator/internal/model"

	"github.com/stretchr/testify/require"
)

type mxAcceptanceCase struct {
	name           string
	email          string
	expectedStatus model.ValidationStatus
	domainExists   bool
	hasMX          bool
}

func mxAcceptanceCases() []mxAcceptanceCase {
	return []mxAcceptanceCase{
		{
			name:           "Valid MX",
			email:          "test@valid.example.com",
			expectedStatus: model.ValidationStatusValid,
			domainExists:   true,
			hasMX:          true,
		},
		{
			name:           "Null MX",
			email:          "test@nullmx.example.com",
			expectedStatus: model.ValidationStatusNoMXRecords,
			domainExists:   true,
		},
		{
			name:           "Existing domain with no MX",
			email:          "test@nomx.example.com",
			expectedStatus: model.ValidationStatusNoMXRecords,
			domainExists:   true,
		},
		{
			name:           "Valid MX without host address",
			email:          "test@mx-only.example.com",
			expectedStatus: model.ValidationStatusValid,
			domainExists:   true,
			hasMX:          true,
		},
		{
			name:           "Nonexistent domain",
			email:          "test@missing.example.com",
			expectedStatus: model.ValidationStatusInvalidDomain,
		},
	}
}

func assertMXResult(t *testing.T, tc mxAcceptanceCase, result *model.EmailValidationResponse) {
	t.Helper()
	require.Equal(t, tc.email, result.Email)
	require.Equal(t, tc.expectedStatus, result.Status, tc.email)
	require.True(t, result.Validations.Syntax)
	require.Equal(t, tc.domainExists, result.Validations.DomainExists, tc.email)
	require.Equal(t, tc.hasMX, result.Validations.MXRecords, tc.email)
	require.Equal(t, tc.hasMX, result.Validations.MailboxExists, tc.email)
}

// TestNullMXRecordAcceptance verifies DNS record interpretation over both
// single-validation HTTP methods.
func TestNullMXRecordAcceptance(t *testing.T) {
	ts := setupAcceptanceTestServer(t)
	t.Cleanup(ts.server.Close)

	for _, tc := range mxAcceptanceCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("POST", func(t *testing.T) {
				body, err := json.Marshal(model.EmailValidationRequest{Email: tc.email})
				require.NoError(t, err)
				resp, err := ts.server.Client().Post(ts.url+"/api/validate", "application/json", bytes.NewReader(body))
				require.NoError(t, err)
				defer func() { require.NoError(t, resp.Body.Close()) }()
				require.Equal(t, http.StatusOK, resp.StatusCode)

				var result model.EmailValidationResponse
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
				assertMXResult(t, tc, &result)
			})
			t.Run("GET", func(t *testing.T) {
				query := url.Values{"email": {tc.email}}
				resp, err := ts.server.Client().Get(ts.url + "/api/validate?" + query.Encode())
				require.NoError(t, err)
				defer func() { require.NoError(t, resp.Body.Close()) }()
				require.Equal(t, http.StatusOK, resp.StatusCode)

				var result model.EmailValidationResponse
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
				assertMXResult(t, tc, &result)
			})
		})
	}
}

// TestBatchNullMXRecordAcceptance verifies mixed DNS outcomes and original
// result ordering over both batch HTTP methods.
func TestBatchNullMXRecordAcceptance(t *testing.T) {
	ts := setupAcceptanceTestServer(t)
	t.Cleanup(ts.server.Close)

	cases := mxAcceptanceCases()
	emails := make([]string, 0, len(cases))
	for _, tc := range cases {
		emails = append(emails, tc.email)
	}

	checkResponse := func(t *testing.T, resp *http.Response) {
		t.Helper()
		require.Equal(t, http.StatusOK, resp.StatusCode)

		var result model.BatchValidationResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
		require.Len(t, result.Results, len(cases))
		for i, tc := range cases {
			assertMXResult(t, tc, &result.Results[i])
		}
	}

	t.Run("POST", func(t *testing.T) {
		body, err := json.Marshal(model.BatchValidationRequest{Emails: emails})
		require.NoError(t, err)
		resp, err := ts.server.Client().Post(ts.url+"/api/validate/batch", "application/json", bytes.NewReader(body))
		require.NoError(t, err)
		defer func() { require.NoError(t, resp.Body.Close()) }()
		checkResponse(t, resp)
	})
	t.Run("GET", func(t *testing.T) {
		query := url.Values{"email": emails}
		resp, err := ts.server.Client().Get(ts.url + "/api/validate/batch?" + query.Encode())
		require.NoError(t, err)
		defer func() { require.NoError(t, resp.Body.Close()) }()
		checkResponse(t, resp)
	})
}
