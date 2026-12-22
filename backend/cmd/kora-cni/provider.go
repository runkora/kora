package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

const ciliumConfig = "cilium-config"

type providerList struct {
	Version string `json:"cniVersion"`
	Name    string `json:"name"`
	Plugins []struct {
		Type string `json:"type"`
	} `json:"plugins"`
}

func provider(data []byte) (bool, error) {
	var cfg providerList
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false, fmt.Errorf("decode provider: %w", err)
	}
	if cfg.Name == "" || len(cfg.Plugins) == 0 {
		return false, errors.New("primary CNI requires a named network and plugin list")
	}
	if !slices.Contains([]string{"0.3.1", "0.4.0", "1.0.0", "1.1.0"}, cfg.Version) {
		return false, fmt.Errorf("unsupported CNI version %q", cfg.Version)
	}
	for _, p := range cfg.Plugins {
		if p.Type == "cilium-cni" {
			return true, nil
		}
	}
	return false, nil
}

// Never mutate customer Cilium settings. A socket-level rewrite in the pod
// can change an application's destination before the iptables redirect.
func validateCilium(data map[string]string) error {
	if data["cni-exclusive"] != "false" {
		return errors.New("chaining with Cilium requires cni.exclusive=false for chaining")
	}
	if data["bpf-lb-sock-hostns-only"] == "true" {
		return nil
	}
	switch data["kube-proxy-replacement"] {
	case "false", "disabled", "":
		if data["enable-socket-lb"] != "true" {
			return nil
		}
	}
	return errors.New("using Cilium socket load balancing requires socketLB.hostNamespaceOnly=true")
}

func preflight(ctx context.Context, data []byte) error {
	cilium, err := provider(data)
	if err != nil || !cilium {
		return err
	}
	config, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	maps := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"})
	ns := os.Getenv("CILIUM_NAMESPACE")
	if ns == "" {
		ns = "kube-system"
	}
	cfg, err := maps.Namespace(ns).Get(ctx, ciliumConfig, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read Cilium settings: %w", err)
	}
	settings, _, err := unstructured.NestedStringMap(cfg.Object, "data")
	if err != nil {
		return fmt.Errorf("decode Cilium settings: %w", err)
	}
	return validateCilium(settings)
}
