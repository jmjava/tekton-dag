package controller

import (
	"context"
	"testing"

	tektondagv1alpha1 "github.com/jmjava/tekton-dag/operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func stackScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := tektondagv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestValidateStackRejectsDuplicateAndIncompleteApps(t *testing.T) {
	dup := &tektondagv1alpha1.Stack{
		Spec: tektondagv1alpha1.StackSpec{
			Name: "s",
			Apps: []tektondagv1alpha1.StackApp{
				{Name: "fe", Repo: "o/fe", Role: "frontend"},
				{Name: "fe", Repo: "o/fe2", Role: "middleware"},
			},
		},
	}
	ok, _, msg := validateStack(dup)
	if ok || msg == "" {
		t.Fatalf("duplicate app names must be invalid, ok=%v msg=%q", ok, msg)
	}

	incomplete := &tektondagv1alpha1.Stack{
		Spec: tektondagv1alpha1.StackSpec{
			Name: "s",
			Apps: []tektondagv1alpha1.StackApp{{Name: "fe", Repo: "o/fe"}},
		},
	}
	ok, _, msg = validateStack(incomplete)
	if ok || msg == "" {
		t.Fatalf("app without role must be invalid, ok=%v msg=%q", ok, msg)
	}
}

func TestStackReconcileReportsMissingInjectionAndNamespace(t *testing.T) {
	s := stackScheme(t)
	stack := &tektondagv1alpha1.Stack{
		ObjectMeta: metav1.ObjectMeta{Name: "stack-one", Namespace: "tekton-pipelines", Generation: 3},
		Spec: tektondagv1alpha1.StackSpec{
			Name:     "stack-one",
			Defaults: &tektondagv1alpha1.StackDefaults{Namespace: "staging"},
			Apps: []tektondagv1alpha1.StackApp{
				{
					Name: "fe", Repo: "o/fe", Role: "frontend",
					Secrets: &tektondagv1alpha1.StackInjection{
						EnvFrom: []string{"fe-secrets", "fe-secrets", ""},
						VolumeMounts: []tektondagv1alpha1.StackVolumeMount{
							{Secret: "fe-files", MountPath: "/etc/fe"},
						},
					},
					Config: &tektondagv1alpha1.StackInjection{
						EnvFrom: []string{"fe-config"},
					},
				},
			},
		},
	}
	presentSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "fe-secrets", Namespace: "staging"}}
	presentCM := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "fe-config", Namespace: "staging"}}
	wrongNSSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "fe-files", Namespace: "tekton-pipelines"}}
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.Stack{}).
		WithObjects(stack, presentSecret, presentCM, wrongNSSecret).
		Build()
	r := &StackReconciler{Client: cl, Scheme: s}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: stack.Name, Namespace: stack.Namespace},
	}); err != nil {
		t.Fatal(err)
	}

	var got tektondagv1alpha1.Stack
	if err := cl.Get(context.Background(), types.NamespacedName{Name: stack.Name, Namespace: stack.Namespace}, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Status.Valid {
		t.Fatalf("expected valid stack, status=%#v", got.Status)
	}
	if got.Status.InjectionNamespace != "staging" {
		t.Fatalf("InjectionNamespace=%q, want staging", got.Status.InjectionNamespace)
	}
	if len(got.Status.MissingSecrets) != 1 || got.Status.MissingSecrets[0] != "fe-files" {
		t.Fatalf("MissingSecrets=%v, want [fe-files] (present in wrong namespace must not count)", got.Status.MissingSecrets)
	}
	if len(got.Status.MissingConfigMaps) != 0 {
		t.Fatalf("MissingConfigMaps=%v, want empty", got.Status.MissingConfigMaps)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Status != metav1.ConditionTrue {
		t.Fatalf("Ready=%v", cond)
	}
}

func TestTeamReconcileRequiresName(t *testing.T) {
	s := stackScheme(t)
	ready := &tektondagv1alpha1.Team{
		ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: "tekton-pipelines", Generation: 2},
		Spec:       tektondagv1alpha1.TeamSpec{Name: "default"},
	}
	invalid := &tektondagv1alpha1.Team{
		ObjectMeta: metav1.ObjectMeta{Name: "blank", Namespace: "tekton-pipelines", Generation: 1},
		Spec:       tektondagv1alpha1.TeamSpec{},
	}
	cl := fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&tektondagv1alpha1.Team{}).
		WithObjects(ready, invalid).
		Build()
	r := &TeamReconciler{Client: cl, Scheme: s}

	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: ready.Name, Namespace: ready.Namespace},
	}); err != nil {
		t.Fatal(err)
	}
	var got tektondagv1alpha1.Team
	if err := cl.Get(context.Background(), types.NamespacedName{Name: ready.Name, Namespace: ready.Namespace}, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Status.Ready {
		t.Fatal("named team should be Ready")
	}

	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: invalid.Name, Namespace: invalid.Namespace},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cl.Get(context.Background(), types.NamespacedName{Name: invalid.Name, Namespace: invalid.Namespace}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Ready {
		t.Fatal("team with empty spec.name must not be Ready")
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady)
	if cond == nil || cond.Reason != "Invalid" {
		t.Fatalf("Ready condition=%v, want Invalid", cond)
	}
}
