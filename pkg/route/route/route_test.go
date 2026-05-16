package route

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	clustersv1alpha1 "knoway.dev/api/clusters/v1alpha1"
	routev1alpha1 "knoway.dev/api/route/v1alpha1"
	clustermanager "knoway.dev/pkg/clusters/manager"
	"knoway.dev/pkg/metadata"
	openaitypes "knoway.dev/pkg/types/openai"
)

func TestRouteFallbackExcludesFailedClusterForRequest(t *testing.T) {
	var badHits atomic.Int32
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		badHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"blocked","code":403}}`))
	}))
	defer badServer.Close()

	var goodHits atomic.Int32
	goodServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		goodHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","object":"chat.completion","created":1,"model":"upstream-good","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer goodServer.Close()

	clustermanager.InitClusterRegister()
	require.NoError(t, clustermanager.UpsertAndRegisterCluster(testCluster("bad-cluster", badServer.URL), nil))
	require.NoError(t, clustermanager.UpsertAndRegisterCluster(testCluster("good-cluster", goodServer.URL), nil))

	route, err := NewWithConfig(&routev1alpha1.Route{
		Name: "public-model",
		Matches: []*routev1alpha1.Match{
			{
				Model: &routev1alpha1.StringMatch{
					Match: &routev1alpha1.StringMatch_Exact{Exact: "public-model"},
				},
			},
		},
		Targets: []*routev1alpha1.RouteTarget{
			{Destination: &routev1alpha1.RouteDestination{Cluster: "bad-cluster"}},
			{Destination: &routev1alpha1.RouteDestination{Cluster: "good-cluster"}},
		},
		Fallback: &routev1alpha1.RouteFallback{
			MaxRetries: uint64Ptr(3),
		},
	}, nil)
	require.NoError(t, err)

	rawReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"public-model","messages":[{"role":"user","content":"Hi"}]}`))
	request, err := openaitypes.NewChatCompletionRequest(rawReq)
	require.NoError(t, err)

	resp, err := route.HandleRequest(metadata.InitMetadataContext(rawReq), request)

	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "good-cluster", resp.GetModel())
	require.Equal(t, int32(1), badHits.Load())
	require.Equal(t, int32(1), goodHits.Load())
}

func testCluster(name string, url string) *clustersv1alpha1.Cluster {
	return &clustersv1alpha1.Cluster{
		Name:              name,
		Type:              clustersv1alpha1.ClusterType_LLM,
		Provider:          clustersv1alpha1.ClusterProvider_OPEN_AI,
		LoadBalancePolicy: clustersv1alpha1.LoadBalancePolicy_ROUND_ROBIN,
		Upstream: &clustersv1alpha1.Upstream{
			Url: url,
		},
	}
}

func uint64Ptr(v uint64) *uint64 {
	return &v
}
