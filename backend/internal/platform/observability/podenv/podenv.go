// Package podenv gives a container built in Go the OpenTelemetry resource
// attributes the chart sets on its own workloads. It is separate from
// observability so services that build no pods do not link the Kubernetes API types.
package podenv

import corev1 "k8s.io/api/core/v1"

// Env sets OTEL_RESOURCE_ATTRIBUTES to the pod's UID, name and namespace from
// the downward API. The UID is the service.instance.id. Replicas exporting to one collector stay separate series.
func Env() []corev1.EnvVar {
	return []corev1.EnvVar{
		fieldEnv("POD_UID", "metadata.uid"),
		fieldEnv("POD_NAME", "metadata.name"),
		fieldEnv("POD_NAMESPACE", "metadata.namespace"),
		{Name: "OTEL_RESOURCE_ATTRIBUTES", Value: "service.instance.id=$(POD_UID),k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(POD_NAMESPACE)"},
	}
}

func fieldEnv(name, path string) corev1.EnvVar {
	return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: path}}}
}
