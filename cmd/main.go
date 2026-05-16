/*
Copyright 2024.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"buf.build/go/protoyaml"
	"github.com/samber/lo"
	"google.golang.org/protobuf/types/known/anypb"
	"sigs.k8s.io/yaml"

	"knoway.dev/cmd/admin"

	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"

	knowaydevv1alpha1 "knoway.dev/api/v1alpha1"

	clusters "knoway.dev/api/clusters/v1alpha1"
	routes "knoway.dev/api/route/v1alpha1"
	"knoway.dev/cmd/gateway"
	"knoway.dev/cmd/server"
	"knoway.dev/config"
	"knoway.dev/pkg/bootkit"
	routemanager "knoway.dev/pkg/route/manager"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	// +kubebuilder:scaffold:imports
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(clientgoscheme.Scheme))

	utilruntime.Must(knowaydevv1alpha1.AddToScheme(clientgoscheme.Scheme))
	// +kubebuilder:scaffold:scheme
}

func main() {
	var (
		metricsAddr       string
		probeAddr         string
		listenerAddr      string
		adminAddr         string
		configPath        string
		staticClusterOnly bool
	)

	flag.StringVar(&listenerAddr, "gateway-listener-address", ":8080", "The address the gateway listener binds to.")
	flag.StringVar(&adminAddr, "admin-listener-address", "127.0.0.1:9080", "The address the admin listener binds to.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metric endpoint binds to. "+
		"Use the port :8080. If not set, it will be 0 in order to disable the metrics server")
	flag.StringVar(&configPath, "config", "config/config.yaml", "Path to the configuration file")
	flag.BoolVar(&staticClusterOnly, "static-cluster-only", false, "If true, only use static cluster configuration and disable the controller.")
	flag.Parse()

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		return
	}

	app := bootkit.New(bootkit.StartTimeout(time.Second * 10)) //nolint:mnd

	logLevel := slog.LevelInfo
	if cfg.Debug {
		logLevel = slog.LevelDebug
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel,
	})))

	// development static server
	devStaticServer := false

	if devStaticServer {
		app.Add(func(_ context.Context, lifeCycle bootkit.LifeCycle) error {
			return gateway.StaticRegisterClusters(gateway.StaticClustersConfig, lifeCycle)
		})
	} else if staticClusterOnly {
		staticClusters, err := toClusterMap(cfg.StaticClusters)
		if err != nil {
			slog.Error("Failed to load static clusters", "error", err)
			return
		}

		staticRoutes, err := toRouteSlice(cfg.StaticRoutes)
		if err != nil {
			slog.Error("Failed to load static routes", "error", err)
			return
		}

		if len(staticClusters) == 0 {
			slog.Warn("No static clusters configured", "config", configPath)
		}

		app.Add(func(_ context.Context, lifeCycle bootkit.LifeCycle) error {
			if err := gateway.StaticRegisterClusters(staticClusters, lifeCycle); err != nil {
				return err
			}

			for _, route := range staticRoutes {
				if err := routemanager.RegisterMatchRouteWithConfig(route, lifeCycle); err != nil {
					return err
				}
			}

			return nil
		})
	} else {
		// Start the server and handle errors gracefully
		app.Add(func(ctx context.Context, lifeCycle bootkit.LifeCycle) error {
			return server.StartController(ctx, lifeCycle,
				metricsAddr,
				probeAddr,
				cfg.Controller)
		})
	}

	staticListeners := toAnySlice(cfg.StaticListeners)

	app.Add(func(ctx context.Context, lifeCycle bootkit.LifeCycle) error {
		return gateway.StartGateway(ctx, lifeCycle,
			listenerAddr,
			staticListeners)
	})
	app.Add(func(ctx context.Context, lifeCycle bootkit.LifeCycle) error {
		return admin.NewAdminServer(ctx, staticListeners, adminAddr, lifeCycle)
	})

	app.Start()
}

func toAnySlice(cfg []map[string]interface{}) []*anypb.Any {
	anys := make([]*anypb.Any, 0, len(cfg))

	for _, c := range cfg {
		bs := lo.Must1(yaml.Marshal(c))
		n := new(anypb.Any)
		lo.Must0(protoyaml.Unmarshal(bs, n))
		anys = append(anys, n)
	}

	return anys
}

func toClusterMap(staticCluster []map[string]interface{}) (map[string]*clusters.Cluster, error) {
	clusterMap := make(map[string]*clusters.Cluster, len(staticCluster))

	for i, c := range staticCluster {
		bs, err := yaml.Marshal(c)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal static cluster %d: %w", i, err)
		}

		cluster := new(clusters.Cluster)
		if err := protoyaml.Unmarshal(bs, cluster); err != nil {
			return nil, fmt.Errorf("failed to unmarshal static cluster %d: %w", i, err)
		}

		if cluster.GetName() == "" {
			return nil, fmt.Errorf("static cluster %d missing name", i)
		}

		clusterMap[cluster.GetName()] = cluster
	}

	return clusterMap, nil
}

func toRouteSlice(staticRoutes []map[string]interface{}) ([]*routes.Route, error) {
	routeSlice := make([]*routes.Route, 0, len(staticRoutes))

	for i, c := range staticRoutes {
		bs, err := yaml.Marshal(c)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal static route %d: %w", i, err)
		}

		route := new(routes.Route)
		if err := protoyaml.Unmarshal(bs, route); err != nil {
			return nil, fmt.Errorf("failed to unmarshal static route %d: %w", i, err)
		}

		if route.GetName() == "" {
			return nil, fmt.Errorf("static route %d missing name", i)
		}

		routeSlice = append(routeSlice, route)
	}

	return routeSlice, nil
}
