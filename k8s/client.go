package k8s

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/vladimirvivien/ktop/internal/psi"
	appsV1 "k8s.io/api/apps/v1"
	batchV1 "k8s.io/api/batch/v1"
	resourcev1 "k8s.io/api/resource/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	_ "k8s.io/client-go/plugin/pkg/client/auth/oidc"
	restclient "k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd/api"
	metricsapi "k8s.io/metrics/pkg/apis/metrics"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"
)

const (
	AllNamespaces = metav1.NamespaceAll
)

var (
	// GVRs used
	GVRs = map[string]schema.GroupVersionResource{
		"nodes":                  {Group: "", Version: "v1", Resource: "nodes"},
		"namespaces":             {Group: "", Version: "v1", Resource: "namespaces"},
		"pods":                   {Group: "", Version: "v1", Resource: "pods"},
		"persistentvolumes":      {Group: "", Version: "v1", Resource: "persistentvolumes"},
		"persistentvolumeclaims": {Group: "", Version: "v1", Resource: "persistentvolumeclaims"},
		"deployments":            {Group: appsV1.GroupName, Version: "v1", Resource: "deployments"},
		"daemonsets":             {Group: appsV1.GroupName, Version: "v1", Resource: "daemonsets"},
		"replicasets":            {Group: appsV1.GroupName, Version: "v1", Resource: "replicasets"},
		"statefulsets":           {Group: appsV1.GroupName, Version: "v1", Resource: "statefulsets"},
		"jobs":                   {Group: batchV1.GroupName, Version: "v1", Resource: "jobs"},
		"cronjobs":               {Group: batchV1.GroupName, Version: "v1", Resource: "cronjobs"},
	}
)

type Client struct {
	sync.RWMutex
	clusterVersion    *version.Info
	namespace         string
	config            *restclient.Config
	apiConfig         api.Config
	clusterContext    string
	username          string
	kubeClient        kubernetes.Interface
	discoClient       discovery.CachedDiscoveryInterface
	metricsClient     *metricsclient.Clientset
	metricsAvailCount int
	metricsAPIVersion string
	draAPIChecked     bool
	draAPIAvailable   bool
	refreshTimeout    time.Duration
	controller        *Controller
}

func New(flags *genericclioptions.ConfigFlags) (*Client, error) {
	if flags == nil {
		return nil, fmt.Errorf("configuration flagset is nil")
	}

	config, err := flags.ToRESTConfig()
	if err != nil {
		return nil, err
	}

	kubeClient, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}

	disco, err := flags.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}

	metrics, err := metricsclient.NewForConfig(config)
	if err != nil {
		return nil, err
	}

	var namespace = *flags.Namespace

	apiCfg, err := flags.ToRawKubeConfigLoader().RawConfig()
	if err != nil {
		return nil, err
	}

	username := "<empty>"
	currCtx, ok := apiCfg.Contexts[apiCfg.CurrentContext]
	if ok {
		username = currCtx.AuthInfo
	}

	// get api server version
	version, err := disco.ServerVersion()
	if err != nil {
		return nil, fmt.Errorf("failed to connect to server to get version: %s", err)
	}

	client := &Client{
		clusterVersion: version,
		namespace:      namespace,
		config:         config,
		apiConfig:      apiCfg,
		clusterContext: apiCfg.CurrentContext,
		username:       username,
		kubeClient:     kubeClient,
		discoClient:    disco,
		metricsClient:  metrics,
	}
	client.controller = newController(client)
	return client, nil
}

// NewWithClient constructs a Client backed by the provided kubernetes.Interface,
// intended for unit tests that supply a fake or mock clientset.
func NewWithClient(kubeClient kubernetes.Interface, namespace, clusterContext string, serverVersion *version.Info) *Client {
	client := &Client{
		clusterVersion: serverVersion,
		namespace:      namespace,
		clusterContext: clusterContext,
		kubeClient:     kubeClient,
	}
	client.controller = newController(client)
	return client
}

func (k8s *Client) Namespace() string {
	return k8s.namespace
}

func (k8s *Client) RESTConfig() *restclient.Config {
	return k8s.config
}

func (k8s *Client) ClusterContext() string {
	return k8s.clusterContext
}

// ClusterName returns the cluster name from kubeconfig (may differ from context name)
func (k8s *Client) ClusterName() string {
	if ctx, ok := k8s.apiConfig.Contexts[k8s.clusterContext]; ok {
		return ctx.Cluster
	}
	return k8s.clusterContext // fallback to context name
}

func (k8s *Client) Username() string {
	return k8s.username
}

func (k8s *Client) GetServerVersion() string {
	if k8s.clusterVersion == nil {
		return ""
	}
	return k8s.clusterVersion.String()
}

// PSIVersionOK reports whether the cluster's Kubernetes server version is at
// or above the PSI GA release (1.36). Below 1.36 PSI values are best-effort
// and may include the zero-emission bug on certain kubelet builds.
func (k8s *Client) PSIVersionOK() bool {
	return psi.ServerVersionOK(k8s.clusterVersion)
}

func findMetricsGroup(groups *metav1.APIGroupList) (avail bool, metricsVer string) {
	metricsVer = "v1beta1"
	if groups == nil {
		return false, metricsVer
	}
	for _, group := range groups.Groups {
		if group.Name == metricsapi.GroupName {
			avail = true
			if group.PreferredVersion.Version == "v1" {
				metricsVer = "v1"
			} else {
				for _, gv := range group.Versions {
					if gv.Version == "v1" {
						metricsVer = "v1"
						break
					}
				}
			}
			break
		}
	}
	return avail, metricsVer
}

// AssertMetricsAvailable checks for available metrics server every 10th invocation.
// Otherwise, it returns the last known registration state of metrics server.
// On a cache miss it invalidates the local discovery cache once so newly enabled
// metrics-server installations are detected immediately instead of reading stale
// ~/.kube/cache/discovery entries.
func (k8s *Client) AssertMetricsAvailable() error {
	k8s.Lock()
	defer k8s.Unlock()

	if k8s.metricsAvailCount != 0 {
		if k8s.metricsAvailCount%10 != 0 {
			k8s.metricsAvailCount++
		} else {
			k8s.metricsAvailCount = 0
		}
		return nil
	}

	if k8s.discoClient == nil {
		return fmt.Errorf("metrics api not available")
	}

	groups, err := k8s.discoClient.ServerGroups()
	if err != nil {
		return err
	}

	avail, metricsVer := findMetricsGroup(groups)
	if !avail {
		// Stale ~/.kube/cache/discovery can omit a recently enabled metrics-server.
		// Invalidate and re-query the live API server once before reporting unavailable.
		k8s.discoClient.Invalidate()
		groups, err = k8s.discoClient.ServerGroups()
		if err != nil {
			return err
		}
		avail, metricsVer = findMetricsGroup(groups)
	}

	if !avail {
		return fmt.Errorf("metrics api not available")
	}

	k8s.metricsAPIVersion = metricsVer
	k8s.metricsAvailCount++

	return nil
}

// ProbeMetricsAvailable performs a fresh, live check that the metrics.k8s.io
// API group is registered AND the metrics-server backend responds to requests.
// RBAC 403 Forbidden responses still confirm that metrics-server is active.
func (k8s *Client) ProbeMetricsAvailable(ctx context.Context) error {
	k8s.Lock()
	k8s.metricsAvailCount = 0
	if k8s.discoClient != nil {
		k8s.discoClient.Invalidate()
	}
	metricsClient := k8s.metricsClient
	k8s.Unlock()

	if err := k8s.AssertMetricsAvailable(); err != nil {
		return err
	}
	if metricsClient == nil {
		return nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := metricsClient.MetricsV1beta1().NodeMetricses().List(probeCtx, metav1.ListOptions{Limit: 1})
	if err != nil && !apierrors.IsForbidden(err) {
		return fmt.Errorf("metrics-server unreachable: %w", err)
	}
	return nil
}

// MetricsAPIVersion returns the negotiated metrics.k8s.io API version ("v1" on
// Kubernetes 1.37+ clusters exposing GA metrics, or "v1beta1" fallback).
func (k8s *Client) MetricsAPIVersion() string {
	k8s.RLock()
	ver := k8s.metricsAPIVersion
	disco := k8s.discoClient
	k8s.RUnlock()
	if ver != "" {
		return ver
	}
	if disco == nil {
		return "v1beta1"
	}
	groups, err := disco.ServerGroups()
	if err != nil {
		return "v1beta1"
	}
	ver = "v1beta1"
	for _, group := range groups.Groups {
		if group.Name == metricsapi.GroupName {
			if group.PreferredVersion.Version == "v1" {
				ver = "v1"
			} else {
				for _, gv := range group.Versions {
					if gv.Version == "v1" {
						ver = "v1"
						break
					}
				}
			}
			break
		}
	}
	k8s.Lock()
	k8s.metricsAPIVersion = ver
	k8s.Unlock()
	return ver
}

// HasResourceV1API reports whether the cluster advertises resource.k8s.io/v1 (DRA).
// When discovery is unavailable (such as unit tests with fake clientsets), it
// returns true so callers fall through to per-resource RBAC/API probes.
func (k8s *Client) HasResourceV1API() bool {
	if k8s == nil {
		return false
	}
	k8s.RLock()
	if k8s.draAPIChecked {
		avail := k8s.draAPIAvailable
		k8s.RUnlock()
		return avail
	}
	disco := k8s.discoClient
	k8s.RUnlock()

	if disco == nil {
		return true
	}

	groups, err := disco.ServerGroups()
	if err != nil || groups == nil {
		return true
	}

	avail := false
	for _, group := range groups.Groups {
		if group.Name != resourcev1.GroupName {
			continue
		}
		if group.PreferredVersion.Version == "v1" {
			avail = true
			break
		}
		for _, gv := range group.Versions {
			if gv.Version == "v1" {
				avail = true
				break
			}
		}
		break
	}

	k8s.Lock()
	k8s.draAPIChecked = true
	k8s.draAPIAvailable = avail
	k8s.Unlock()
	return avail
}

func (k8s *Client) Controller() *Controller {
	return k8s.controller
}

func (k8s *Client) GetMetricsClient() *metricsclient.Clientset {
	return k8s.metricsClient
}

// AssertCoreAuthz verifies read access to core resources using lightweight
// GET requests instead of SelfSubjectAccessReview, keeping ktop fully read-only.
// When a specific namespace is configured, 403 Forbidden on cluster-scoped
// resources (namespaces, nodes) logs a warning and continues so users with
// namespace-only RoleBindings can still inspect workload pods.
func (k8s *Client) AssertCoreAuthz(ctx context.Context) error {
	listOpts := metav1.ListOptions{Limit: 1}
	namespaceScoped := k8s.namespace != AllNamespaces

	if _, err := k8s.kubeClient.CoreV1().Namespaces().List(ctx, listOpts); err != nil {
		if apierrors.IsForbidden(err) {
			if namespaceScoped {
				slog.Warn("user not authorized to list namespaces; continuing in namespace-scoped mode", "namespace", k8s.namespace)
			} else {
				return fmt.Errorf("user not authorized to list namespaces: %w", err)
			}
		} else {
			return fmt.Errorf("failed to list namespaces: %w", err)
		}
	}

	if _, err := k8s.kubeClient.CoreV1().Nodes().List(ctx, listOpts); err != nil {
		if apierrors.IsForbidden(err) {
			if namespaceScoped {
				slog.Warn("user not authorized to list nodes; continuing in namespace-scoped mode", "namespace", k8s.namespace)
			} else {
				return fmt.Errorf("user not authorized to list nodes: %w", err)
			}
		} else {
			return fmt.Errorf("failed to list nodes: %w", err)
		}
	}

	if _, err := k8s.kubeClient.CoreV1().Pods(k8s.namespace).List(ctx, listOpts); err != nil {
		if apierrors.IsForbidden(err) {
			return fmt.Errorf("user not authorized to list pods: %w", err)
		}
		return fmt.Errorf("failed to list pods: %w", err)
	}

	return nil
}
