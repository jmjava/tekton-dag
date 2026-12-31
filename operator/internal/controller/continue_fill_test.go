package controller

import (
	"context"
	"strings"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	"github.com/jmjava/tekton-dag/operator/internal/pipeline"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func sourcePipelineRun(name, ns string) *unstructured.Unstructured {
	pr := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
		},
		"spec": map[string]any{
			"params": []any{
				map[string]any{"name": "git-url", "value": "https://github.com/example/platform.git"},
				map[string]any{"name": "git-revision", "value": "main"},
				map[string]any{"name": "changed-app", "value": "demo-fe"},
				map[string]any{"name": "intercept-backend", "value": "mirrord"},
			},
		},
	}}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	return pr
}

func sourceTaskRun(name, ns, prName, pvc string, results []any) *unstructured.Unstructured {
	tr := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "TaskRun",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels":    map[string]any{"tekton.dev/pipelineRun": prName},
		},
		"spec": map[string]any{
			"workspaces": []any{
				map[string]any{
					"name": "shared-workspace",
					"persistentVolumeClaim": map[string]any{
						"claimName": pvc,
					},
				},
			},
		},
	}}
	tr.SetGroupVersionKind(pipeline.TaskRunListGVK.GroupVersion().WithKind("TaskRun"))
	if results != nil {
		_ = unstructured.SetNestedSlice(tr.Object, results, "status", "results")
	}
	return tr
}

func TestFillContinueResolvesPriorStackRunPipelineName(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	srcRun := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-source", Namespace: ns},
		Spec:       tektondagv1alpha1.StackRunSpec{Mode: tektondagv1alpha1.StackRunModePR},
		Status:     tektondagv1alpha1.StackRunStatus{PipelineRunName: "legacy-pr-name"},
	}
	pr := sourcePipelineRun("legacy-pr-name", ns)
	tr := sourceTaskRun("tr-source", ns, "legacy-pr-name", "ws-from-source", []any{
		map[string]any{"name": "stack-json", "value": `{"apps":[]}`},
		map[string]any{"name": "built-images", "value": `{"demo-fe":"img"}`},
		map[string]any{"name": "build-apps", "value": "demo-fe"},
	})
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
		WithObjects(srcRun, pr, tr).
		Build()
	r := &StackRunReconciler{Client: cl, Scheme: s}
	opt := pipeline.Options{ContinueFrom: "sr-source"}
	if err := r.fillContinue(context.Background(), &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-continue", Namespace: ns},
	}, &opt); err != nil {
		t.Fatal(err)
	}
	if opt.WorkspacePVC != "ws-from-source" {
		t.Fatalf("WorkspacePVC=%q", opt.WorkspacePVC)
	}
	if opt.GitURL != "https://github.com/example/platform.git" || opt.ChangedApp != "demo-fe" {
		t.Fatalf("params not copied: git=%q app=%q", opt.GitURL, opt.ChangedApp)
	}
	if opt.ContinueImages != `{"demo-fe":"img"}` {
		t.Fatalf("ContinueImages=%q", opt.ContinueImages)
	}
}

func TestFillContinueRequiresWorkspacePVCAndBuildResults(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)

	t.Run("missing pvc", func(t *testing.T) {
		pr := sourcePipelineRun("src-pr", ns)
		tr := sourceTaskRun("tr-nopvc", ns, "src-pr", "", []any{
			map[string]any{"name": "stack-json", "value": `{"apps":[]}`},
			map[string]any{"name": "built-images", "value": `{"demo-fe":"img"}`},
		})
		cl := fake.NewClientBuilder().WithScheme(s).WithObjects(pr, tr).Build()
		r := &StackRunReconciler{Client: cl, Scheme: s}
		err := r.fillContinue(context.Background(), &tektondagv1alpha1.StackRun{
			ObjectMeta: metav1.ObjectMeta{Name: "sr-continue", Namespace: ns},
		}, &pipeline.Options{ContinueFrom: "src-pr"})
		if err == nil || !strings.Contains(err.Error(), "workspace PVC not found") {
			t.Fatalf("err=%v, want workspace PVC not found", err)
		}
	})

	t.Run("missing built-images", func(t *testing.T) {
		pr := sourcePipelineRun("src-pr", ns)
		tr := sourceTaskRun("tr-noimg", ns, "src-pr", "ws-pvc", []any{
			map[string]any{"name": "stack-json", "value": `{"apps":[]}`},
		})
		cl := fake.NewClientBuilder().WithScheme(s).WithObjects(pr, tr).Build()
		r := &StackRunReconciler{Client: cl, Scheme: s}
		err := r.fillContinue(context.Background(), &tektondagv1alpha1.StackRun{
			ObjectMeta: metav1.ObjectMeta{Name: "sr-continue", Namespace: ns},
		}, &pipeline.Options{ContinueFrom: "src-pr"})
		if err == nil || !strings.Contains(err.Error(), "resolve-stack/build-apps results missing") {
			t.Fatalf("err=%v, want missing results", err)
		}
	})
}

func TestReconcileContinueFailedSetsError(t *testing.T) {
	ns := "tekton-pipelines"
	s := testScheme(t)
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "sr-continue-fail", Namespace: ns},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:         tektondagv1alpha1.StackRunModePR,
			ContinueFrom: "missing-source",
			StackFile:    "stacks/stack-one.yaml",
		},
	}
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
		WithObjects(run).
		Build()

	_, got := reconcileStackRun(t, cl, s, run.Name, ns)
	if got.Status.Phase != "Error" {
		t.Fatalf("phase=%q, want Error", got.Status.Phase)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "ContinueFailed" {
		t.Fatalf("Ready condition=%v, want ContinueFailed", cond)
	}
	pr := &unstructured.Unstructured{}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	if err := cl.Get(context.Background(), types.NamespacedName{Name: run.Name, Namespace: ns}, pr); err == nil {
		t.Fatal("continue failure must not create a PipelineRun")
	}
}
