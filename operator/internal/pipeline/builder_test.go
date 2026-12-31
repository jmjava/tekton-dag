package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func mr(v int) *int { return &v }

func TestBuildersMatchGolden(t *testing.T) {
	fixtures := filepath.Join("testdata", "golden")

	optBase := Options{
		NameSuffix:    "fixed",
		Namespace:     "tekton-pipelines",
		StackFile:     "stacks/stack-one.yaml",
		GitURL:        "https://github.com/jmjava/tekton-dag.git",
		GitRevision:   "main",
		ImageRegistry: "localhost:5000",
		CacheRepo:     "localhost:5000/kaniko-cache",
		Timeout:       "2h",
		MaxRetries:    mr(2),
	}

	prOpt := optBase
	prOpt.ChangedApp = "demo-fe"
	prOpt.PRNumber = 42
	prOpt.AppRevisions = `{"demo-fe":"abc123"}`
	prOpt.InterceptBackend = "mirrord"

	mergeOpt := optBase
	mergeOpt.ChangedApp = "demo-fe"

	promoteOpt := optBase
	promoteOpt.ChangedApp = "demo-fe"
	promoteOpt.ReleaseVersion = "0.1.0"
	promoteOpt.TargetEnvironment = "staging"
	promoteOpt.TargetRegistry = "ghcr.io/example"
	promoteOpt.CredentialsSecret = "regcred"
	promoteOpt.RequireApproval = true
	promoteOpt.ApprovedBy = "alice"

	tests := []struct {
		file  string
		build func() (map[string]any, error)
	}{
		{"pr.json", func() (map[string]any, error) {
			u, err := BuildPR(prOpt)
			if err != nil {
				return nil, err
			}
			return u.Object, nil
		}},
		{"bootstrap.json", func() (map[string]any, error) {
			u, err := BuildBootstrap(optBase)
			if err != nil {
				return nil, err
			}
			return u.Object, nil
		}},
		{"merge.json", func() (map[string]any, error) {
			u, err := BuildMerge(mergeOpt)
			if err != nil {
				return nil, err
			}
			return u.Object, nil
		}},
		{"promote.json", func() (map[string]any, error) {
			u, err := BuildPromote(promoteOpt)
			if err != nil {
				return nil, err
			}
			return u.Object, nil
		}},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			got, err := tt.build()
			if err != nil {
				t.Fatal(err)
			}
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(fixtures, tt.file)
			wantBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden %s: %v (run scripts/generate-pipelinerun-goldens.py)", path, err)
			}
			var want, gotNorm any
			if err := json.Unmarshal(wantBytes, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(gotJSON, &gotNorm); err != nil {
				t.Fatal(err)
			}
			wantCanon, _ := json.Marshal(want)
			gotCanon, _ := json.Marshal(gotNorm)
			if string(wantCanon) != string(gotCanon) {
				t.Fatalf("mismatch for %s\nwant: %s\ngot:  %s", tt.file, wantCanon, gotCanon)
			}
		})
	}
}

func paramMap(t *testing.T, u *unstructured.Unstructured) map[string]string {
	t.Helper()
	params, found, err := unstructured.NestedSlice(u.Object, "spec", "params")
	if err != nil || !found {
		t.Fatalf("params missing: found=%v err=%v", found, err)
	}
	out := map[string]string{}
	for _, p := range params {
		m, ok := p.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		val, _ := m["value"].(string)
		out[name] = val
	}
	return out
}

func TestBuildPRCompileImagesAndDefaults(t *testing.T) {
	retries := 5
	u, err := BuildPR(Options{
		NameSuffix:    "fixed",
		Namespace:     "tekton-pipelines",
		StackFile:     "stacks/stack-one.yaml",
		GitURL:        "https://github.com/jmjava/tekton-dag.git",
		GitRevision:   "main",
		ChangedApp:    "demo-fe",
		PRNumber:      7,
		MaxRetries:    &retries,
		CompileImages: map[string]string{"npm": "img:npm", "mirrord": "img:mirrord", "pip": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	params := paramMap(t, u)
	if params["app-revisions"] != "{}" {
		t.Fatalf("app-revisions=%q, want {}", params["app-revisions"])
	}
	if params["intercept-backend"] != "mirrord" {
		t.Fatalf("intercept-backend=%q, want default mirrord", params["intercept-backend"])
	}
	if params["compile-image-npm"] != "img:npm" || params["compile-image-mirrord"] != "img:mirrord" {
		t.Fatalf("compile images=%v", params)
	}
	if _, ok := params["compile-image-pip"]; ok {
		t.Fatal("empty compile image must be omitted")
	}
	if params["max-retries"] != "5" {
		t.Fatalf("max-retries=%q, want 5", params["max-retries"])
	}
}

func TestBuildBootstrapOmitsMirrordCompileImage(t *testing.T) {
	u, err := BuildBootstrap(Options{
		NameSuffix:    "fixed",
		StackFile:     "stacks/stack-one.yaml",
		CompileImages: map[string]string{"npm": "img:npm", "mirrord": "img:mirrord"},
	})
	if err != nil {
		t.Fatal(err)
	}
	params := paramMap(t, u)
	if params["compile-image-npm"] != "img:npm" {
		t.Fatalf("compile-image-npm=%q", params["compile-image-npm"])
	}
	if _, ok := params["compile-image-mirrord"]; ok {
		t.Fatal("bootstrap must not emit compile-image-mirrord")
	}
}

func TestBuildPRContinueRequiresWorkspacePVC(t *testing.T) {
	_, err := BuildPRContinue(Options{ContinueFrom: "stack-pr-1"})
	if err == nil {
		t.Fatal("expected error when workspace PVC is empty")
	}
}

func TestBuildPRContinue(t *testing.T) {
	opt := Options{
		NameSuffix:        "fixed",
		Namespace:         "tekton-pipelines",
		GitURL:            "https://github.com/jmjava/tekton-dag.git",
		GitRevision:       "main",
		ChangedApp:        "demo-fe",
		WorkspacePVC:      "ws-pvc",
		ContinueStackJSON: `{"apps":[]}`,
		ContinueBuildApps: "demo-fe",
		ContinueImages:    `{"demo-fe":"img"}`,
		ContinueFrom:      "stack-pr-1",
	}
	u, err := BuildPRContinue(opt)
	if err != nil {
		t.Fatal(err)
	}
	if u.GetName() != "stack-pr-continue-fixed" {
		t.Fatalf("name=%s", u.GetName())
	}
	ref, _, _ := unstructured.NestedString(u.Object, "spec", "pipelineRef", "name")
	if ref != "stack-pr-continue" {
		t.Fatalf("pipelineRef=%s", ref)
	}
}
