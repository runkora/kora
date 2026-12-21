package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
)

// The host plugin only receives non-secret network settings. The projected
// API credential stays inside the installer and rotates with its pod.
func serve(ctx context.Context, l net.Listener, dns string) error {
	config, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	config.QPS, config.Burst = 40, 80
	cl, err := metadata.NewForConfig(config)
	if err != nil {
		return err
	}
	pods := cl.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"})
	for {
		c, e := l.Accept()
		if e != nil {
			return e
		}
		go handle(ctx, c, pods, dns)
	}
}

func handle(ctx context.Context, c net.Conn, pods metadata.Getter, dns string) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	var args string
	if json.NewDecoder(io.LimitReader(c, 8192)).Decode(&args) != nil {
		return
	}
	ns, name, uid := podArgs(args)
	if len(validation.IsDNS1123Label(ns)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return
	}
	pod, err := pods.Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil || pod.DeletionTimestamp != nil || (uid != "" && uid != string(pod.UID)) {
		return
	}
	s := selection{Mode: pod.Annotations["runkora.io/capture"], DNS: dns, Sandbox: pod.Labels["runkora.io/role"] == "sandbox", MCP: pod.Annotations["runkora.io/mcp-port"]}
	if s.Mode == serviceMode && (s.Sandbox || pod.Labels["runkora.io/managed-agent"] == "true") {
		s.Mode = "invalid"
	}
	_ = json.NewEncoder(c).Encode(s)
}

func podArgs(args string) (ns, name, uid string) {
	for arg := range strings.SplitSeq(args, ";") {
		k, v, _ := strings.Cut(arg, "=")
		switch k {
		case "K8S_POD_NAMESPACE":
			ns = v
		case "K8S_POD_NAME":
			name = v
		case "K8S_POD_UID":
			uid = v
		}
	}
	return ns, name, uid
}
