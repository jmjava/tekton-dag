package controller

import (
	"context"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	"github.com/jmjava/tekton-dag/operator/internal/pipeline"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func prStackRun(name, ns string) *tektondagv1alpha1.StackRun {
	return &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: types.UID("uid-" + name)},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode:       tektondagv1alpha1.StackRunModePR,
			StackRef:   "stack-one",
			ChangedApp: "demo-fe",
			PRNumber:   7,
		},
	}
}

func pipelineRunObj(name, ns string, labels map[string]string) *unstructured.Unstructured {
	pr := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
		},
	}}
	if labels != nil {
		pr.SetLabels(labels)
	}
	pr.SetGroupVersionKind(pipeline.PipelineRunGVK)
	return pr
}

func fakeReconciler(t *testing.T, objs []client.Object, funcs interceptor.Funcs) (*StackRunReconciler, client.Client) {
	t.Helper()
	s := testScheme(t)
	b := fake.NewClientBuilder().
		WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.StackRun{}).
		WithObjects(objs...)
	if funcs.Get != nil || funcs.List != nil || funcs.Create != nil {
		b = b.WithInterceptorFuncs(funcs)
	}
	cl := b.Build()
	return &StackRunReconciler{Client: cl, Scheme: s}, cl
}

func requestFor(run *tektondagv1alpha1.StackRun) ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Name: run.Name, Namespace: run.Namespace}}
}

func getStackRun(t *testing.T, cl client.Client, run *tektondagv1alpha1.StackRun) *tektondagv1alpha1.StackRun {
	t.Helper()
	got := &tektondagv1alpha1.StackRun{}
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(run), got); err != nil {
		t.Fatal(err)
	}
	return got
}

func pipelineRunExists(t *testing.T, cl client.Client, name, ns string) bool {
	t.Helper()
	pr := pipelineRunObj(name, ns, nil)
	err := cl.Get(context.Background(), types.NamespacedName{Name: name, Namespace: ns}, pr)
	if err == nil {
		return true
	}
	if apierrors.IsNotFound(err) {
		return false
	}
	t.Fatal(err)
	return false
}

func TestReconcileMissingStackRefStaysPendingAndRequeues(t *testing.T) {
	ns := "tekton-pipelines"
	run := prStackRun("stackrun-pr-wait", ns)
	r, cl := fakeReconciler(t, []client.Object{run}, interceptor.Funcs{})

	res, err := r.Reconcile(context.Background(), requestFor(run))
	if err != nil {
		t.Fatalf("missing Stack CR must requeue, not fail: %v", err)
	}
	if res.RequeueAfter != stackNotReadyRetry {
		t.Fatalf("RequeueAfter=%s want %s", res.RequeueAfter, stackNotReadyRetry)
	}

	got := getStackRun(t, cl, run)
	if got.Status.Phase != phasePending {
		t.Fatalf("phase=%q want %s (must not become Error while Stack CR is late)", got.Status.Phase, phasePending)
	}
	if got.Status.PipelineRunName != "" {
		t.Fatalf("PipelineRunName=%q, want empty", got.Status.PipelineRunName)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "StackNotReady" || cond.Status != metav1.ConditionFalse {
		t.Fatalf("Ready condition=%v", cond)
	}
	if pipelineRunExists(t, cl, run.Name, ns) {
		t.Fatal("must not create a PipelineRun before the Stack CR exists")
	}
}

func TestReconcileCreatesPipelineRunAfterLateStackAppears(t *testing.T) {
	ns := "tekton-pipelines"
	run := prStackRun("stackrun-pr-late-stack", ns)
	r, cl := fakeReconciler(t, []client.Object{run}, interceptor.Funcs{})

	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Create(context.Background(), sampleStack(ns)); err != nil {
		t.Fatal(err)
	}

	res, err := r.Reconcile(context.Background(), requestFor(run))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != pipelineStatusRetry {
		t.Fatalf("RequeueAfter=%s want %s", res.RequeueAfter, pipelineStatusRetry)
	}

	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("PipelineRunName=%q want %s", got.Status.PipelineRunName, run.Name)
	}
	if got.Status.Phase != phasePending {
		t.Fatalf("phase=%q want %s", got.Status.Phase, phasePending)
	}
	if !pipelineRunExists(t, cl, run.Name, ns) {
		t.Fatal("expected PipelineRun after Stack CR appeared")
	}
}

func TestReconcileInvalidSpecStillErrors(t *testing.T) {
	ns := "tekton-pipelines"
	run := &tektondagv1alpha1.StackRun{
		ObjectMeta: metav1.ObjectMeta{Name: "stackrun-pr-invalid", Namespace: ns},
		Spec: tektondagv1alpha1.StackRunSpec{
			Mode: tektondagv1alpha1.StackRunModePR,
		},
	}
	r, cl := fakeReconciler(t, []client.Object{run}, interceptor.Funcs{})

	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.Phase != "Error" {
		t.Fatalf("phase=%q want Error for a permanently invalid spec", got.Status.Phase)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "InvalidSpec" {
		t.Fatalf("Ready condition=%v", cond)
	}
}

func TestReconcileStackRefAPIErrorFailsClosed(t *testing.T) {
	ns := "tekton-pipelines"
	run := prStackRun("stackrun-pr-api-error", ns)
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(ns)}, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*tektondagv1alpha1.Stack); ok {
				return apierrors.NewInternalError(errString("apiserver unavailable"))
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})

	if _, err := r.Reconcile(context.Background(), requestFor(run)); err != nil {
		t.Fatal(err)
	}
	got := getStackRun(t, cl, run)
	if got.Status.Phase != "Error" {
		t.Fatalf("phase=%q want Error when Stack lookup fails for a reason other than NotFound", got.Status.Phase)
	}
	if pipelineRunExists(t, cl, run.Name, ns) {
		t.Fatal("must not create a PipelineRun after a Stack lookup API error")
	}
}

func TestReconcileAdoptsAlreadyExistsPipelineRunWithMatchingLabel(t *testing.T) {
	ns := "tekton-pipelines"
	run := prStackRun("stackrun-pr-adopt", ns)
	existing := pipelineRunObj(run.Name, ns, map[string]string{labelStackRun: run.Name})
	hidden := true
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(ns), existing}, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if hidden && isPipelineRun(obj) && key.Name == run.Name {
				return apierrors.NewNotFound(schema.GroupResource{Group: "tekton.dev", Resource: "pipelineruns"}, key.Name)
			}
			return c.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if hidden && isPipelineRunList(list) {
				return nil
			}
			return c.List(ctx, list, opts...)
		},
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if isPipelineRun(obj) {
				hidden = false
				return apierrors.NewAlreadyExists(schema.GroupResource{Group: "tekton.dev", Resource: "pipelineruns"}, obj.GetName())
			}
			return c.Create(ctx, obj, opts...)
		},
	})

	res, err := r.Reconcile(context.Background(), requestFor(run))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != pipelineStatusRetry {
		t.Fatalf("RequeueAfter=%s want %s", res.RequeueAfter, pipelineStatusRetry)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != run.Name {
		t.Fatalf("PipelineRunName=%q want adopted name %s", got.Status.PipelineRunName, run.Name)
	}
}

func TestReconcileAlreadyExistsForeignPipelineRunRequeues(t *testing.T) {
	ns := "tekton-pipelines"
	run := prStackRun("stackrun-pr-foreign", ns)
	existing := pipelineRunObj(run.Name, ns, map[string]string{labelStackRun: "someone-else"})
	hidden := true
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(ns), existing}, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if hidden && isPipelineRun(obj) && key.Name == run.Name {
				return apierrors.NewNotFound(schema.GroupResource{Group: "tekton.dev", Resource: "pipelineruns"}, key.Name)
			}
			return c.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if hidden && isPipelineRunList(list) {
				return nil
			}
			return c.List(ctx, list, opts...)
		},
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if isPipelineRun(obj) {
				hidden = false
				return apierrors.NewAlreadyExists(schema.GroupResource{Group: "tekton.dev", Resource: "pipelineruns"}, obj.GetName())
			}
			return c.Create(ctx, obj, opts...)
		},
	})

	res, err := r.Reconcile(context.Background(), requestFor(run))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != stackNotReadyRetry {
		t.Fatalf("RequeueAfter=%s want %s", res.RequeueAfter, stackNotReadyRetry)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != "" {
		t.Fatalf("must not adopt a PipelineRun labeled for another StackRun, got %q", got.Status.PipelineRunName)
	}
}

func TestReconcileAlreadyExistsGetFailureRequeues(t *testing.T) {
	ns := "tekton-pipelines"
	run := prStackRun("stackrun-pr-get-miss", ns)
	r, cl := fakeReconciler(t, []client.Object{run, sampleStack(ns)}, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if isPipelineRun(obj) && key.Name == run.Name {
				return apierrors.NewNotFound(schema.GroupResource{Group: "tekton.dev", Resource: "pipelineruns"}, key.Name)
			}
			return c.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if isPipelineRunList(list) {
				return nil
			}
			return c.List(ctx, list, opts...)
		},
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if isPipelineRun(obj) {
				return apierrors.NewAlreadyExists(schema.GroupResource{Group: "tekton.dev", Resource: "pipelineruns"}, obj.GetName())
			}
			return c.Create(ctx, obj, opts...)
		},
	})

	res, err := r.Reconcile(context.Background(), requestFor(run))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != stackNotReadyRetry {
		t.Fatalf("RequeueAfter=%s want %s", res.RequeueAfter, stackNotReadyRetry)
	}
	got := getStackRun(t, cl, run)
	if got.Status.PipelineRunName != "" {
		t.Fatalf("PipelineRunName=%q, want empty until the existing object can be read", got.Status.PipelineRunName)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func isPipelineRun(obj client.Object) bool {
	u, ok := obj.(*unstructured.Unstructured)
	return ok && u.GroupVersionKind() == pipeline.PipelineRunGVK
}

func isPipelineRunList(list client.ObjectList) bool {
	u, ok := list.(*unstructured.UnstructuredList)
	return ok && u.GroupVersionKind().Kind == "PipelineRunList"
}
