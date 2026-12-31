package controller

import (
	"context"
	"errors"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/jmjava/tekton-dag/operator/internal/pipeline"
)

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := tektondagv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

const testNamespace = "tekton-pipelines"

func sampleStack(ns string) *tektondagv1alpha1.Stack {
	return &tektondagv1alpha1.Stack{
		ObjectMeta: metav1.ObjectMeta{Name: "stack-one", Namespace: ns},
		Spec: tektondagv1alpha1.StackSpec{
			Name:      "stack-one",
			StackFile: "stacks/stack-one.yaml",
			GitURL:    "https://github.com/jmjava/tekton-dag.git",
			Apps: []tektondagv1alpha1.StackApp{
				{Name: "demo-fe", Repo: "jmjava/tekton-dag-demo-fe"},
			},
		},
	}
}

func TestOptionsFromStackRunReadsPRAnnotation(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(sampleStack(ns)).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "stackrun-pr-abc",
			Namespace:   ns,
			Annotations: map[string]string{"tektondag.io/pr-number": "42"},
		},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModePR,
			ChangedApp: "demo-fe",
		},
	}
	opt, err := r.optionsFromStackRun(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if opt.PRNumber != 42 {
		t.Fatalf("PRNumber=%d want 42 from annotation", opt.PRNumber)
	}
	if opt.StackFile != "stacks/stack-one.yaml" {
		t.Fatalf("StackFile=%q", opt.StackFile)
	}
	if run.Spec.StackRef != "" {
		t.Fatalf("must not mutate spec.stackRef, got %q", run.Spec.StackRef)
	}
}

func TestLookupStackByRepoShort(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(sampleStack(ns)).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr", Namespace: ns},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModeMerge,
			ChangedApp: "tekton-dag-demo-fe",
		},
	}
	st, app, err := r.lookupStack(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if st == nil || st.Name != "stack-one" {
		t.Fatalf("stack=%v", st)
	}
	if app != "demo-fe" {
		t.Fatalf("app=%q want demo-fe", app)
	}
}

func TestFindExistingPipelineRunByNameAndLabel(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	named := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      "stackrun-bootstrap-x",
			"namespace": ns,
			"labels":    map[string]any{labelStackRun: "stackrun-bootstrap-x"},
		},
	}}
	named.SetGroupVersionKind(pipeline.PipelineRunGVK)
	labeled := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      "old-random-name",
			"namespace": ns,
			"labels":    map[string]any{labelStackRun: "stackrun-legacy"},
		},
	}}
	labeled.SetGroupVersionKind(pipeline.PipelineRunGVK)

	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(named, labeled).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}

	got, err := r.findExistingPipelineRun(context.Background(), &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-bootstrap-x", Namespace: ns},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "stackrun-bootstrap-x" {
		t.Fatalf("got %q want stackrun-bootstrap-x", got)
	}

	got, err = r.findExistingPipelineRun(context.Background(), &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-legacy", Namespace: ns},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "old-random-name" {
		t.Fatalf("got %q want old-random-name (label adopt)", got)
	}

	got, err = r.findExistingPipelineRun(context.Background(), &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "missing", Namespace: ns},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestMapPipelineRunToStackRun(t *testing.T) {
	pr := &unstructured.Unstructured{}
	pr.SetNamespace("tekton-pipelines")
	pr.SetLabels(map[string]string{labelStackRun: "sr-1"})
	reqs := mapPipelineRunToStackRun(context.Background(), pr)
	if len(reqs) != 1 || reqs[0].Name != "sr-1" || reqs[0].Namespace != "tekton-pipelines" {
		t.Fatalf("reqs=%v", reqs)
	}
	if reqs := mapPipelineRunToStackRun(context.Background(), &unstructured.Unstructured{}); len(reqs) != 0 {
		t.Fatalf("unlabeled should be empty")
	}
}

func TestOptionsFromStackRunMissingStackRefRequeues(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	cl := fake.NewClientBuilder().WithScheme(s).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-pr-wait", Namespace: ns},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModePR,
			StackRef:   "stack-one",
			ChangedApp: "demo-fe",
			PRNumber:   1,
		},
	}
	_, err := r.optionsFromStackRun(context.Background(), run)
	var pending errStackNotReady
	if !errors.As(err, &pending) {
		t.Fatalf("want errStackNotReady, got %v", err)
	}
}

func TestOptionsFromStackRunModeValidation(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(sampleStack(ns)).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}

	cases := []struct {
		name string
		spec tektondagv1alpha1.StackRunSpec
	}{
		{name: "pr missing changedApp and prNumber", spec: tektondagv1alpha1.StackRunSpec{
			Mode: tektondagv1alpha1.StackRunModePR, StackRef: "stack-one",
		}},
		{name: "merge missing changedApp", spec: tektondagv1alpha1.StackRunSpec{
			Mode: tektondagv1alpha1.StackRunModeMerge, StackRef: "stack-one",
		}},
		{name: "promote missing release fields", spec: tektondagv1alpha1.StackRunSpec{
			Mode: tektondagv1alpha1.StackRunModePromote, StackRef: "stack-one", ChangedApp: "demo-fe",
		}},
		{name: "unknown mode", spec: tektondagv1alpha1.StackRunSpec{
			Mode: "nightly", StackRef: "stack-one", ChangedApp: "demo-fe",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := &tektondagv1alpha1.StackRun{
				ObjectMeta: metav1.ObjectMeta{Name: "sr-invalid", Namespace: ns},
				Spec:       tc.spec,
			}
			if _, err := r.optionsFromStackRun(context.Background(), run); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}

	t.Run("missing stackFile and stackRef", func(t *testing.T) {
		empty := fake.NewClientBuilder().WithScheme(s).Build()
		emptyReconciler := &StackRunReconciler{Client: empty, Scheme: s}
		run := &tektondagv1alpha1.StackRun{
			ObjectMeta: metav1.ObjectMeta{Name: "sr-invalid", Namespace: ns},
			Spec:       tektondagv1alpha1.StackRunSpec{Mode: tektondagv1alpha1.StackRunModeBootstrap},
		}
		if _, err := emptyReconciler.optionsFromStackRun(context.Background(), run); err == nil {
			t.Fatal("expected validation error")
		}
	})

	t.Run("continueFrom skips stackFile requirement", func(t *testing.T) {
		run := &tektondagv1alpha1.StackRun{
			ObjectMeta: metav1.ObjectMeta{Name: "sr-continue", Namespace: ns},
			Spec: tektondagv1alpha1.StackRunSpec{
				Mode:         tektondagv1alpha1.StackRunModePR,
				ContinueFrom: "sr-source",
			},
		}
		opt, err := r.optionsFromStackRun(context.Background(), run)
		if err != nil {
			t.Fatal(err)
		}
		if opt.ContinueFrom != "sr-source" {
			t.Fatalf("ContinueFrom=%q", opt.ContinueFrom)
		}
	})

	t.Run("pipelineNamespace overrides options namespace", func(t *testing.T) {
		run := &tektondagv1alpha1.StackRun{
			ObjectMeta: metav1.ObjectMeta{Name: "sr-ns", Namespace: ns},
			Spec: tektondagv1alpha1.StackRunSpec{
				Mode:              tektondagv1alpha1.StackRunModeBootstrap,
				StackRef:          "stack-one",
				PipelineNamespace: "pipelines",
			},
		}
		opt, err := r.optionsFromStackRun(context.Background(), run)
		if err != nil {
			t.Fatal(err)
		}
		if opt.Namespace != "pipelines" {
			t.Fatalf("Namespace=%q, want pipelines", opt.Namespace)
		}
		if opt.StackFile != "stacks/stack-one.yaml" {
			t.Fatalf("StackFile=%q", opt.StackFile)
		}
	})
}

func TestLookupStackBootstrapUsesSoleStack(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(sampleStack(ns)).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-boot", Namespace: ns},
		Spec:       tektondagv1alpha1.StackRunSpec{Mode: tektondagv1alpha1.StackRunModeBootstrap},
	}
	st, app, err := r.lookupStack(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if st == nil || st.Name != "stack-one" {
		t.Fatalf("stack=%v", st)
	}
	if app != "" {
		t.Fatalf("bootstrap sole-stack lookup should not invent changedApp, got %q", app)
	}
}

func TestFindExistingIgnoresOtherNamespace(t *testing.T) {
	s := testScheme(t)
	pr := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      "stackrun-x",
			"namespace": "other",
		},
	}}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	cl := fake.NewClientBuilder().WithScheme(s).WithObjects(pr).Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	got, err := r.findExistingPipelineRun(context.Background(), &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-x", Namespace: "tekton-pipelines"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("must not adopt other-namespace PR, got %q", got)
	}
}
