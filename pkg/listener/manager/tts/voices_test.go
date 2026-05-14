package tts

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/moeru-ai/unspeech/pkg/backend/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1alpha1 "knoway.dev/api/clusters/v1alpha1"
)

func TestListVoicesForCluster_OpenAI(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Name:     "test-openai-tts",
		Provider: v1alpha1.ClusterProvider_OPEN_AI_V1_SPEECH,
	}

	req := httptest.NewRequest("GET", "/", nil)
	voices, err := listVoicesForCluster(req, cluster)
	require.NoError(t, err)
	assert.Len(t, voices, 9)

	expectedIDs := []string{"alloy", "ash", "coral", "echo", "fable", "nova", "onyx", "sage", "shimmer"}
	gotIDs := make([]string, len(voices))

	for i, v := range voices {
		gotIDs[i] = v.ID
		assert.NotEmpty(t, v.PreviewAudioURL, "preview URL should be populated")
		assert.NotEmpty(t, v.Languages, "languages should be populated")
	}

	assert.ElementsMatch(t, expectedIDs, gotIDs)
}

func TestListVoicesForCluster_Unimplemented(t *testing.T) {
	// Koemotion returns nil voices because unspeech hasn't implemented listing yet;
	// knoway silently skips such clusters rather than surfacing the error.
	cluster := &v1alpha1.Cluster{
		Name:     "test-koemotion",
		Provider: v1alpha1.ClusterProvider_KOEMOTION_V1,
	}

	req := httptest.NewRequest("GET", "/", nil)
	voices, err := listVoicesForCluster(req, cluster)
	// Default branch returns (nil, nil) for unknown/unmapped providers.
	require.NoError(t, err)
	assert.Empty(t, voices)
}

func TestAggregateVoices_PartialFailureSurfacesErrors(t *testing.T) {
	// Reproduces the production case where microsoft cluster returned 429 but
	// the gateway silently returned 200 with a truncated voices list, so the
	// frontend never knew anything was wrong.
	clusters := []*v1alpha1.Cluster{
		{Name: "microsoft/v1", Provider: v1alpha1.ClusterProvider_MICROSOFT_SPEECH_SERVICE_V1},
		{Name: "openai/v1", Provider: v1alpha1.ClusterProvider_OPEN_AI_V1_SPEECH},
	}

	fetch := func(_ *http.Request, c *v1alpha1.Cluster) ([]types.Voice, error) {
		if c.GetName() == "microsoft/v1" {
			return nil, errors.New("microsoft speech returned 429: Quota Exceeded")
		}

		return []types.Voice{{ID: "alloy", Name: "Alloy"}}, nil
	}

	req := httptest.NewRequest("GET", "/", nil)
	resp := aggregateVoices(req, clusters, fetch)

	require.Len(t, resp.Errors, 1)
	assert.Equal(t, "microsoft/v1", resp.Errors[0].Cluster)
	assert.Contains(t, resp.Errors[0].Error, "Quota Exceeded")

	// Successful cluster's voices survive partial failure.
	require.Len(t, resp.Voices, 1)
	assert.Equal(t, "alloy", resp.Voices[0].ID)
	assert.Equal(t, []string{"openai/v1"}, resp.Voices[0].CompatibleModels)
}

func TestAggregateVoices_AllSuccessOmitsErrorsField(t *testing.T) {
	// Backwards-compat guard: when nothing fails, the JSON shape must stay
	// identical to the legacy {voices: [...]} contract — no errors key.
	clusters := []*v1alpha1.Cluster{
		{Name: "openai/v1", Provider: v1alpha1.ClusterProvider_OPEN_AI_V1_SPEECH},
	}
	fetch := func(_ *http.Request, _ *v1alpha1.Cluster) ([]types.Voice, error) {
		return []types.Voice{{ID: "alloy"}}, nil
	}

	resp := aggregateVoices(httptest.NewRequest("GET", "/", nil), clusters, fetch)

	assert.Empty(t, resp.Errors, "Errors slice must stay empty so json:omitempty drops the key")
	assert.Len(t, resp.Voices, 1)
}

func TestMicrosoftRegion(t *testing.T) {
	tests := []struct {
		name       string
		url        string
		wantRegion string
		wantErr    bool
	}{
		{
			name:       "eastasia region",
			url:        "https://eastasia.tts.speech.microsoft.com/cognitiveservices/v1",
			wantRegion: "eastasia",
		},
		{
			name:       "westus2 region",
			url:        "https://westus2.tts.speech.microsoft.com/cognitiveservices/v1",
			wantRegion: "westus2",
		},
		{
			name:    "invalid URL",
			url:     "://invalid-url",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			region, err := microsoftRegion(tt.url)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantRegion, region)
		})
	}
}
