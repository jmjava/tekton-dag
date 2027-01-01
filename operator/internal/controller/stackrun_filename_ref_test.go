package controller

import (
	"context"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func vendorStack(ns string) *tektondagv1alpha1.Stack {
	return &tektondagv1alpha1.Stack{
		ObjectMeta: metav1.ObjectMeta{Name: "stack-two-vendor", Namespace: ns},
		Spec: tektondagv1alpha1.StackSpec{
			Name:      "stack-two",
			StackFile: "stacks/stack-two-vendor.yaml",
			GitURL:    "https://github.com/jmjava/tekton-dag.git",
			Apps: []tektondagv1alpha1.StackApp{
				{Name: "vendor-fe", Repo: "jmjava/vendor-fe", Role: "frontend"},
			},
		},
	}
}

func TestOptionsFromStackRunUsesFilenameStackRefWhenSpecNameDiffers(t *testing.T) {
	s := testScheme(t)
	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(vendorStack(testNamespace)).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-vendor", Namespace: testNamespace},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModePR,
			StackRef:   "stack-two-vendor",
			ChangedApp: "vendor-fe",
			PRNumber:   9,
		},
	}
	opt, err := r.optionsFromStackRun(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if opt.StackFile != "stacks/stack-two-vendor.yaml" {
		t.Fatalf("StackFile=%q, want stacks/stack-two-vendor.yaml (not spec.name stack-two)", opt.StackFile)
	}
}

func TestReconcileYAMLNameStackRefDoesNotMatchFilenameCR(t *testing.T) {
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-pr-old-name", Namespace: testNamespace, UID: types.UID("uid-old-name")},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModePR,
			StackRef:   "stack-two",
			ChangedApp: "vendor-fe",
			PRNumber:   9,
		},
	}
	r, cl := fakeReconciler(t, []client.Object{run, vendorStack(testNamespace)}, interceptor.Funcs{})

	res, err := r.Reconcile(context.Background(), requestFor(run))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != stackNotReadyRetry {
		t.Fatalf("RequeueAfter=%s want %s", res.RequeueAfter, stackNotReadyRetry)
	}
	got := getStackRun(t, cl, run)
	if got.Status.Phase != phasePending {
		t.Fatalf("phase=%q want %s", got.Status.Phase, phasePending)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "StackNotReady" {
		t.Fatalf("Ready condition=%v, want StackNotReady", cond)
	}
	if pipelineRunExists(t, cl, run.Name, testNamespace) {
		t.Fatal("YAML spec.name must not satisfy stackRef lookup")
	}
}

func TestReconcileFilenameStackRefCreatesPipelineRun(t *testing.T) {
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-pr-vendor", Namespace: testNamespace, UID: types.UID("uid-vendor")},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModePR,
			StackRef:   "stack-two-vendor",
			ChangedApp: "vendor-fe",
			PRNumber:   9,
		},
	}
	r, cl := fakeReconciler(t, []client.Object{run, vendorStack(testNamespace)}, interceptor.Funcs{})
	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("PipelineRunName=%q", got.Status.PipelineRunName)
	}
	if !pipelineRunExists(t, cl, run.Name, testNamespace) {
		t.Fatal("expected PipelineRun for filename stackRef")
	}
}
