package humanset

import (
	"math"
	"testing"
)

func TestCohenKappaExactCases(t *testing.T) {
	t.Run("完全一致", func(t *testing.T) {
		a := []string{"body", "heading_1", "abstract_body", "title"}
		b := []string{"body", "heading_1", "abstract_body", "title"}
		res, err := CohenKappa(a, b, 0.80)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Kappa == nil || math.Abs(*res.Kappa-1.0) > 1e-9 || !res.MeetsThreshold || res.Degenerate {
			t.Fatalf("got %#v, want kappa=1.0 and meets_threshold=true", res)
		}
	})

	t.Run("已知混淆矩阵手算值", func(t *testing.T) {
		// 10 对: (A=yes,B=yes)=4, (A=yes,B=no)=1, (A=no,B=yes)=2, (A=no,B=no)=3
		// po = 7/10 = 0.70
		// pA_yes = 0.5, pB_yes = 0.6; pA_no = 0.5, pB_no = 0.4
		// pe = 0.5*0.6 + 0.5*0.4 = 0.50
		// kappa = (0.70 - 0.50) / (1 - 0.50) = 0.40
		a := []string{"yes", "yes", "yes", "yes", "yes", "no", "no", "no", "no", "no"}
		b := []string{"yes", "yes", "yes", "yes", "no", "yes", "yes", "no", "no", "no"}
		res, err := CohenKappa(a, b, 0.80)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Kappa == nil || math.Abs(*res.Kappa-0.40) > 1e-9 {
			t.Fatalf("kappa = %v, want 0.40", res.Kappa)
		}
		if res.MeetsThreshold {
			t.Fatal("meets_threshold = true for kappa=0.40 < 0.80")
		}
	})

	t.Run("随机一致期望接近0", func(t *testing.T) {
		a := []string{"x", "x", "y", "y"}
		b := []string{"x", "y", "x", "y"}
		res, err := CohenKappa(a, b, 0.80)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Kappa == nil || math.Abs(*res.Kappa) > 1e-9 {
			t.Fatalf("kappa = %v, want 0", res.Kappa)
		}
	})

	t.Run("负一致率", func(t *testing.T) {
		a := []string{"x", "x", "y", "y"}
		b := []string{"y", "y", "x", "x"}
		res, err := CohenKappa(a, b, 0.80)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Kappa == nil || *res.Kappa >= 0 {
			t.Fatalf("kappa = %v, want < 0", res.Kappa)
		}
	})

	t.Run("单一类别退化不虚报1.0", func(t *testing.T) {
		a := []string{"body", "body", "body"}
		b := []string{"body", "body", "body"}
		res, err := CohenKappa(a, b, 0.80)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !res.Degenerate || res.Kappa != nil || res.MeetsThreshold {
			t.Fatalf("got %#v, want Degenerate=true, Kappa=nil, MeetsThreshold=false", res)
		}
	})

	t.Run("长度不等报错", func(t *testing.T) {
		if _, err := CohenKappa([]string{"a"}, []string{"a", "b"}, 0.80); err == nil {
			t.Fatal("expected length mismatch error")
		}
	})
}

func TestComputeDatasetAgreementMissingPenalty(t *testing.T) {
	dir := copyExampleDataset(t)
	// 在 annotator-b.json 中删掉一条 node 标注，验证单侧漏标计入分歧并拉低 κ。
	annBPath := dir + "/annotations/example-dev-01/annotator-b.json"
	annB, err := LoadAnnotation(annBPath)
	if err != nil {
		t.Fatal(err)
	}
	annB.Nodes = annB.Nodes[:len(annB.Nodes)-1]
	writeJSONFile(t, annBPath, annB)

	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := ComputeDatasetAgreement(dir, m, DefaultKappaThreshold)
	if err != nil {
		t.Fatal(err)
	}
	roleRes := ag["role"]
	if roleRes.Kappa == nil || *roleRes.Kappa >= 1.0 {
		t.Fatalf("role kappa = %#v, want < 1.0 when annotator B misses a node", roleRes)
	}
	if roleRes.ObservedAgreement >= 1.0 {
		t.Fatalf("observed_agreement = %f, want < 1.0", roleRes.ObservedAgreement)
	}
}
