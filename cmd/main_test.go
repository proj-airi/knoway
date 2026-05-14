package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestToRouteSlice(t *testing.T) {
	routes, err := toRouteSlice([]map[string]interface{}{
		{
			"name": "openai/gpt-5-mini",
			"matches": []map[string]interface{}{
				{
					"model": map[string]interface{}{
						"exact": "openai/gpt-5-mini",
					},
				},
			},
			"loadBalancePolicy": "LOAD_BALANCE_POLICY_ROUND_ROBIN",
			"targets": []map[string]interface{}{
				{
					"destination": map[string]interface{}{
						"cluster": "openai/gpt-5-mini",
						"weight":  1,
					},
				},
				{
					"destination": map[string]interface{}{
						"cluster": "openai/gpt-5-mini-openai",
						"weight":  1,
					},
				},
			},
			"fallback": map[string]interface{}{
				"maxRetries": 3,
				"preDelay":   "1s",
				"postDelay":  "1s",
			},
		},
	})

	require.NoError(t, err)
	require.Len(t, routes, 1)

	route := routes[0]
	require.Equal(t, "openai/gpt-5-mini", route.GetName())
	require.Equal(t, "openai/gpt-5-mini", route.GetMatches()[0].GetModel().GetExact())
	require.Len(t, route.GetTargets(), 2)
	require.Equal(t, "openai/gpt-5-mini", route.GetTargets()[0].GetDestination().GetCluster())
	require.Equal(t, uint64(3), route.GetFallback().GetMaxRetries())
	require.Equal(t, time.Second, route.GetFallback().GetPreDelay().AsDuration())
	require.Equal(t, time.Second, route.GetFallback().GetPostDelay().AsDuration())
}
