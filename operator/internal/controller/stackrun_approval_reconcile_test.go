package controller

import (
	"context"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func promoteStackRun(name, approvedBy string) *tektondagv1alpha1.StackRun {
	return &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace, UID: types.UID("uid-" + name)},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:              tektondagv1alpha1.StackRunModePromote,
			StackRef:          "stack-one",
			ChangedApp:        "demo-fe",
			ReleaseVersion:    "1.2.3",
			TargetEnvironment: "staging",
			RequireApproval:   true,
			ApprovedBy:        approvedBy,
		},
	}
}

func TestReconcilePromoteRequireApprovalDoesNotCreatePipelineRun(t *testing.T) {
	run := promoteStackRun("stackrun-promote-wait", "")
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(testNamespace)}, interceptor.Funcs{})

	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.Phase != "PendingApproval" {
		t.Fatalf("phase=%q want PendingApproval", got.Status.Phase)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "PendingApproval" {
		t.Fatalf("Ready condition=%v, want PendingApproval", cond)
	}
	if pipelineRunExists(t, cl, run.Name, testNamespace) {
		t.Fatal("unapproved promote must not create a PipelineRun")
	}
}

func TestReconcilePromoteCreatesPipelineRunAfterApproval(t *testing.T) {
	run := promoteStackRun("stackrun-promote-ok", "alice")
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(testNamespace)}, interceptor.Funcs{})

	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("PipelineRunName=%q", got.Status.PipelineRunName)
	}
	if !pipelineRunExists(t, cl, run.Name, testNamespace) {
		t.Fatal("approved promote must create a PipelineRun")
	}
}
