// Package build runs image builds as Tekton TaskRuns (git clone + Kaniko) on the build cluster.
package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var TaskRunGVR = schema.GroupVersionResource{Group: "tekton.dev", Version: "v1", Resource: "taskruns"}

type Images struct {
	Git    string `env:"KUBELY_BUILD_GIT_IMAGE" envDefault:"alpine/git:2.47.2"`
	Kaniko string `env:"KUBELY_BUILD_KANIKO_IMAGE" envDefault:"gcr.io/kaniko-project/executor:v1.23.2"`
}

// Request is everything a build needs. All user-controlled strings are passed to
// containers via env vars from a Secret, never interpolated into scripts.
type Request struct {
	Namespace  string
	Name       string // TaskRun name, e.g. kubely-build-123
	Labels     map[string]string
	CloneURL   string
	GitUser    string
	GitPass    string
	Ref        string // commit SHA to check out
	Dockerfile string // relative to context
	Context    string // directory within repo
	Image      string // destination ref
	Registry   string // registry host for docker config
	RegUser    string
	RegPass    string
}

const cloneScript = `#!/bin/sh
set -eu
git config --global credential.helper '!f() { echo "username=${GIT_USER}"; echo "password=${GIT_PASS}"; }; f'
git init -q /workspace/src && cd /workspace/src
git remote add origin "$CLONE_URL"
git fetch -q --depth 1 origin "$GIT_REF"
git checkout -q FETCH_HEAD
git log -1 --format='%H %s'
`

func dockerConfig(host, user, pass string) []byte {
	auth := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
	b, _ := json.Marshal(map[string]any{"auths": map[string]any{host: map[string]string{"auth": auth}}})
	return b
}

func taskRun(r Request, img Images) *unstructured.Unstructured {
	secretEnv := func(keys ...string) []any {
		var out []any
		for _, k := range keys {
			out = append(out, map[string]any{"name": k, "valueFrom": map[string]any{
				"secretKeyRef": map[string]any{"name": r.Name, "key": k}}})
		}
		return out
	}
	labels := map[string]any{"app.kubernetes.io/managed-by": "kubely"}
	for k, v := range r.Labels {
		labels[k] = v
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1", "kind": "TaskRun",
		"metadata": map[string]any{"name": r.Name, "namespace": r.Namespace, "labels": labels},
		"spec": map[string]any{
			"timeout": "1h0m0s",
			"taskSpec": map[string]any{
				"volumes": []any{map[string]any{"name": "docker-config", "secret": map[string]any{
					"secretName": r.Name, "items": []any{map[string]any{"key": "config.json", "path": "config.json"}}}}},
				"steps": []any{
					map[string]any{"name": "clone", "image": img.Git, "script": cloneScript,
						"env": secretEnv("GIT_USER", "GIT_PASS", "CLONE_URL", "GIT_REF")},
					map[string]any{"name": "build", "image": img.Kaniko,
						"env": append(secretEnv("DOCKERFILE", "CONTEXT", "DESTINATION"),
							map[string]any{"name": "DOCKER_CONFIG", "value": "/kaniko/.docker"}),
						// $(VAR) here is expanded by Kubernetes from the container env.
						"args": []any{"--dockerfile=$(DOCKERFILE)", "--context=dir://$(CONTEXT)",
							"--destination=$(DESTINATION)", "--cache=false"},
						"volumeMounts": []any{map[string]any{"name": "docker-config", "mountPath": "/kaniko/.docker"}}},
				},
			},
		},
	}}
}

func clean(p, def string) string {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" || p == "." {
		return def
	}
	return p
}

// Start creates the credentials Secret and the TaskRun, then makes the TaskRun own the Secret
// so both are garbage-collected together.
func Start(ctx context.Context, rc *rest.Config, cs kubernetes.Interface, r Request, img Images) error {
	if strings.Contains(r.Dockerfile, "..") || strings.Contains(r.Context, "..") {
		return fmt.Errorf("dockerfile/context must not contain '..'")
	}
	ctxDir := "/workspace/src"
	if c := clean(r.Context, ""); c != "" {
		ctxDir += "/" + c
	}
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: r.Name, Namespace: r.Namespace,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "kubely"}},
		StringData: map[string]string{
			"GIT_USER": r.GitUser, "GIT_PASS": r.GitPass, "CLONE_URL": r.CloneURL, "GIT_REF": r.Ref,
			"DOCKERFILE": ctxDir + "/" + clean(r.Dockerfile, "Dockerfile"), "CONTEXT": ctxDir, "DESTINATION": r.Image,
			"config.json": string(dockerConfig(r.Registry, r.RegUser, r.RegPass)),
		},
	}
	if _, err := cs.CoreV1().Secrets(r.Namespace).Create(ctx, sec, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create build secret: %w", err)
	}
	dc, err := dynamic.NewForConfig(rc)
	if err != nil {
		return err
	}
	tr, err := dc.Resource(TaskRunGVR).Namespace(r.Namespace).Create(ctx, taskRun(r, img), metav1.CreateOptions{})
	if err != nil {
		_ = cs.CoreV1().Secrets(r.Namespace).Delete(ctx, r.Name, metav1.DeleteOptions{})
		return fmt.Errorf("create taskrun (is Tekton installed on the build cluster?): %w", err)
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"ownerReferences": []any{map[string]any{
		"apiVersion": "tekton.dev/v1", "kind": "TaskRun", "name": tr.GetName(), "uid": tr.GetUID()}}}})
	_, err = cs.CoreV1().Secrets(r.Namespace).Patch(ctx, r.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

type State struct {
	Done      bool
	Succeeded bool
	Message   string
	PodName   string
}

// Get reads the TaskRun's Succeeded condition. notFound means the run was deleted.
func Get(ctx context.Context, rc *rest.Config, ns, name string) (st State, notFound bool, err error) {
	dc, err := dynamic.NewForConfig(rc)
	if err != nil {
		return st, false, err
	}
	u, err := dc.Resource(TaskRunGVR).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return st, true, nil
	}
	if err != nil {
		return st, false, err
	}
	st.PodName, _, _ = unstructured.NestedString(u.Object, "status", "podName")
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] != "Succeeded" {
			continue
		}
		st.Message, _ = m["message"].(string)
		switch m["status"] {
		case "True":
			st.Done, st.Succeeded = true, true
		case "False":
			st.Done = true
		}
	}
	return st, false, nil
}

// Steps lists the step containers in log order.
var Steps = []string{"step-clone", "step-build"}

// Logs streams one step container's logs. follow keeps the stream open while it runs.
func Logs(ctx context.Context, cs kubernetes.Interface, ns, pod, container string, follow bool) (io.ReadCloser, error) {
	return cs.CoreV1().Pods(ns).GetLogs(pod, &corev1.PodLogOptions{Container: container, Follow: follow}).Stream(ctx)
}
