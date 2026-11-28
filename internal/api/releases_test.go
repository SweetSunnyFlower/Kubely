package api

import (
	"testing"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

func TestImageRef(t *testing.T) {
	for _, ok := range []string{"harbor.x/p/app:1.0", "nginx:1.27", "reg:5000/a/b:v1", "r.io/a@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"} {
		if !imageRef.MatchString(ok) {
			t.Errorf("want valid: %s", ok)
		}
	}
	for _, bad := range []string{"", "nginx", "a b:1", "harbor.x/p/app", "x:1;rm"} {
		if imageRef.MatchString(bad) {
			t.Errorf("want invalid: %s", bad)
		}
	}
}

func TestValidStrategy(t *testing.T) {
	w := func(v int32) *int32 { return &v }
	cases := []struct {
		spec v1.ApplicationSpec
		ok   bool
	}{
		{v1.ApplicationSpec{}, true},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyRolling}}, true},
		{v1.ApplicationSpec{Port: 80, Strategy: &v1.Strategy{Type: v1.StrategyBlueGreen, AutoPromote: true}}, true},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyBlueGreen}}, false},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyCanary}}, true},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyCanary, Steps: []v1.CanaryStep{
			{SetWeight: w(30)}, {Pause: &v1.PauseStep{Duration: "5m"}}, {Pause: &v1.PauseStep{}}}}}, true},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyCanary, Steps: []v1.CanaryStep{{SetWeight: w(101)}}}}, false},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyCanary, Steps: []v1.CanaryStep{{Pause: &v1.PauseStep{Duration: "soon"}}}}}, false},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: v1.StrategyCanary, Steps: []v1.CanaryStep{{}}}}, false},
		{v1.ApplicationSpec{Strategy: &v1.Strategy{Type: "Shadow"}}, false},
	}
	for i, c := range cases {
		if err := validStrategy(c.spec); (err == nil) != c.ok {
			t.Errorf("case %d: err = %v, want ok=%v", i, err, c.ok)
		}
	}
}
