package controller

import (
	"context"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	"github.com/jmjava/tekton-dag/operator/internal/pipeline"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func createdPipelineRun(t *testing.T, cl client.Client, name, ns string) *unstructured.Unstructured {
	t.Helper()
	pr := &unstructured.Unstructured{}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	if err := cl.Get(context.Background(), types.NamespacedName{Name: name, Namespace: ns}, pr); err != nil {
		t.Fatalf("PipelineRun %s/%s: %v", ns, name, err)
	}
	return pr
}

func pipelineParamValue(t *testing.T, pr *unstructured.Unstructured, name string) string {
	t.Helper()
	params, found, err := unstructured.NestedSlice(pr.Object, "spec", "params")
	if err != nil || !found {
		t.Fatalf("params missing: found=%v err=%v", found, err)
	}
	for _, raw := range params {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if p["name"] == name {
			v, _ := p["value"].(string)
			return v
		}
	}
	t.Fatalf("param %q not found", name)
	return ""
}

func TestReconcileMergeCreatesMergeReleasePipelineRun(t *testing.T) {
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-merge-fe", Namespace: testNamespace, UID: types.UID("uid-merge")},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModeMerge,
			StackRef:   "stack-one",
			ChangedApp: "demo-fe",
		},
	}
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(testNamespace)}, interceptor.Funcs{})
	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("PipelineRunName=%q", got.Status.PipelineRunName)
	}
	pr := createdPipelineRun(t, cl, run.Name, testNamespace)
	ref, _, _ := unstructured.NestedString(pr.Object, "spec", "pipelineRef", "name")
	if ref != "stack-merge-release" {
		t.Fatalf("pipelineRef=%q, want stack-merge-release", ref)
	}
	if pipelineParamValue(t, pr, "changed-app") != "demo-fe" {
		t.Fatalf("changed-app=%q", pipelineParamValue(t, pr, "changed-app"))
	}
	if pipelineParamValue(t, pr, "stack-file") != "stacks/stack-one.yaml" {
		t.Fatalf("stack-file=%q", pipelineParamValue(t, pr, "stack-file"))
	}
	if pr.GetLabels()[labelStackRun] != run.Name {
		t.Fatalf("stackrun label=%q", pr.GetLabels()[labelStackRun])
	}
}

func TestReconcilePromoteWithoutApprovalCreatesPromotePipelineRun(t *testing.T) {
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-promote-now", Namespace: testNamespace, UID: types.UID("uid-promote")},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:              tektondagv1alpha1.StackRunModePromote,
			StackRef:          "stack-one",
			ChangedApp:        "demo-fe",
			ReleaseVersion:    "1.2.3",
			TargetEnvironment: "staging",
			TargetRegistry:    "localhost:5001",
			RequireApproval:   false,
		},
	}
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(testNamespace)}, interceptor.Funcs{})
	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("PipelineRunName=%q", got.Status.PipelineRunName)
	}
	pr := createdPipelineRun(t, cl, run.Name, testNamespace)
	ref, _, _ := unstructured.NestedString(pr.Object, "spec", "pipelineRef", "name")
	if ref != "stack-promote" {
		t.Fatalf("pipelineRef=%q, want stack-promote", ref)
	}
	if pipelineParamValue(t, pr, "release-version") != "1.2.3" {
		t.Fatalf("release-version=%q", pipelineParamValue(t, pr, "release-version"))
	}
	if pipelineParamValue(t, pr, "target-environment") != "staging" {
		t.Fatalf("target-environment=%q", pipelineParamValue(t, pr, "target-environment"))
	}
	if pipelineParamValue(t, pr, "changed-app") != "demo-fe" {
		t.Fatalf("changed-app=%q", pipelineParamValue(t, pr, "changed-app"))
	}
}

func TestApplyStackDefaultsPrefersStackFileOverSpecName(t *testing.T) {
	opt := pipeline.Options{}
	stack := &tektondagv1alpha1.Stack{
		Spec: tektondagv1alpha1.StackSpec{
			Name:      "stack-two",
			StackFile: "stacks/stack-two-vendor.yaml",
			GitURL:    "https://github.com/jmjava/tekton-dag.git",
			Defaults:  &tektondagv1alpha1.StackDefaults{ImageRegistry: "localhost:5000"},
		},
	}
	applyStackDefaults(&opt, stack)
	if opt.StackFile != "stacks/stack-two-vendor.yaml" {
		t.Fatalf("StackFile=%q, want stacks/stack-two-vendor.yaml", opt.StackFile)
	}
	if opt.GitURL != stack.Spec.GitURL {
		t.Fatalf("GitURL=%q", opt.GitURL)
	}
	if opt.ImageRegistry != "localhost:5000" {
		t.Fatalf("ImageRegistry=%q", opt.ImageRegistry)
	}
}
