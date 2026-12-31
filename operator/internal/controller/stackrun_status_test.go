package controller

import (
	"context"
	"testing"
	"time"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	"github.com/jmjava/tekton-dag/operator/internal/pipeline"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func statusScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := testScheme(t)
	return s
}

func pipelineRunWithPhase(name, ns, phase string) *unstructured.Unstructured {
	pr := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels":    map[string]any{labelStackRun: name},
		},
	}}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	if phase != "" {
		_ = unstructured.SetNestedSlice(pr.Object, []any{
			map[string]any{"type": "Succeeded", "status": "False", "reason": phase},
		}, "status", "conditions")
	}
	return pr
}

func reconcileStackRun(t *testing.T, cl client.Client, s *runtime.Scheme, name, ns string) (ctrl.Result, tektondagv1alpha1.StackRun) {
	t.Helper()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	res, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: name, Namespace: ns},
	})
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	var got tektondagv1alpha1.StackRun
	if err := cl.Get(context.Background(), types.NamespacedName{Name: name, Namespace: ns}, &got); err != nil {
		t.Fatalf("get StackRun: %v", err)
	}
	return res, got
}

func TestSyncPipelineStatusMissingPipelineRunFailsClosed(t *testing.T) {
	ns := "tekton-pipelines"
	s := statusScheme(t)
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-missing-pr", Namespace: ns},
		Spec:       tektondagv1alpha1.StackRunSpec{Mode: tektondagv1alpha1.StackRunModeBootstrap, StackFile: "stacks/stack-one.yaml"},
		Status:     tektondagv1alpha1.StackRunStatus{PipelineRunName: "sr-missing-pr", Phase: phasePending},
	}
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
		WithObjects(run).
		Build()

	res, got := reconcileStackRun(t, cl, s, run.Name, ns)
	if res.RequeueAfter != 0 {
		t.Fatalf("RequeueAfter=%s, want 0 after PipelineRunMissing", res.RequeueAfter)
	}
	if got.Status.Phase != "Error" {
		t.Fatalf("phase=%q, want Error", got.Status.Phase)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "PipelineRunMissing" {
		t.Fatalf("Ready condition=%v, want PipelineRunMissing", cond)
	}
}

func TestSyncPipelineStatusTerminalAndRunningPhases(t *testing.T) {
	ns := "tekton-pipelines"
	cases := []struct {
		phase       string
		wantReady   metav1.ConditionStatus
		wantRequeue time.Duration
	}{
		{phase: "Succeeded", wantReady: metav1.ConditionTrue, wantRequeue: 0},
		{phase: "Failed", wantReady: metav1.ConditionFalse, wantRequeue: 0},
		{phase: "Cancelled", wantReady: metav1.ConditionFalse, wantRequeue: 0},
		{phase: "Running", wantReady: metav1.ConditionFalse, wantRequeue: pipelineStatusRetry},
	}
	for _, tc := range cases {
		t.Run(tc.phase, func(t *testing.T) {
			s := statusScheme(t)
			run := &tektondagv1alpha1.StackRun{
				ObjectMeta: metav1.ObjectMeta{Name: "sr-" + tc.phase, Namespace: ns},
				Spec:       tektondagv1alpha1.StackRunSpec{Mode: tektondagv1alpha1.StackRunModeBootstrap, StackFile: "stacks/stack-one.yaml"},
				Status:     tektondagv1alpha1.StackRunStatus{PipelineRunName: "sr-" + tc.phase, Phase: phasePending},
			}
			pr := pipelineRunWithPhase(run.Name, ns, tc.phase)
			cl := fake.NewClientBuilder().WithScheme(s).
				WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
				WithObjects(run, pr).
				Build()

			res, got := reconcileStackRun(t, cl, s, run.Name, ns)
			if got.Status.Phase != tc.phase {
				t.Fatalf("phase=%q, want %q", got.Status.Phase, tc.phase)
			}
			if res.RequeueAfter != tc.wantRequeue {
				t.Fatalf("RequeueAfter=%s, want %s", res.RequeueAfter, tc.wantRequeue)
			}
			cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
			if cond == nil || cond.Status != tc.wantReady {
				t.Fatalf("Ready=%v, want %s", cond, tc.wantReady)
			}
		})
	}
}

func TestSyncPipelineStatusUsesPipelineNamespace(t *testing.T) {
	runNS := "team-ns"
	prNS := "tekton-pipelines"
	s := statusScheme(t)
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-cross-ns", Namespace: runNS},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:              tektondagv1alpha1.StackRunModeBootstrap,
			StackFile:         "stacks/stack-one.yaml",
			PipelineNamespace: prNS,
		},
		Status: tektondagv1alpha1.StackRunStatus{PipelineRunName: "sr-cross-ns", Phase: phasePending},
	}
	pr := pipelineRunWithPhase(run.Name, prNS, "Succeeded")
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
		WithObjects(run, pr).
		Build()

	_, got := reconcileStackRun(t, cl, s, run.Name, runNS)
	if got.Status.Phase != "Succeeded" {
		t.Fatalf("phase=%q, want Succeeded from PipelineRun in %s", got.Status.Phase, prNS)
	}
}

func TestReconcileCreatesPipelineRunInPipelineNamespace(t *testing.T) {
	runNS := "team-ns"
	prNS := "tekton-pipelines"
	s := statusScheme(t)
	stack := sampleStack(runNS)
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-create-ns", Namespace: runNS},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:              tektondagv1alpha1.StackRunModeBootstrap,
			StackRef:          "stack-one",
			PipelineNamespace: prNS,
		},
	}
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
		WithObjects(stack, run).
		Build()

	_, got := reconcileStackRun(t, cl, s, run.Name, runNS)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("pipelineRunName=%q", got.Status.PipelineRunName)
	}
	pr := &unstructured.Unstructured{}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	if err := cl.Get(context.Background(), types.NamespacedName{Name: run.Name, Namespace: prNS}, pr); err != nil {
		t.Fatalf("PipelineRun not created in %s: %v", prNS, err)
	}
	wrongNS := &unstructured.Unstructured{}
	wrongNS.SetGroupVersionKind(pipeline.PipelineRunGVK)
	if err := cl.Get(context.Background(), types.NamespacedName{Name: run.Name, Namespace: runNS}, wrongNS); err == nil {
		t.Fatal("PipelineRun must not be created in the StackRun namespace when pipelineNamespace is set")
	}
}
