package telemetry

import (
	"strings"
	"testing"
)

func TestRulesYAMLConsistencyWithAlerts(t *testing.T) {
	yaml := RulesYAML()

	if !strings.Contains(yaml, "groups:") {
		t.Fatalf("missing groups: header in rules YAML:\n%s", yaml)
	}
	if !strings.Contains(yaml, "name: offgrid") {
		t.Fatalf("missing name: offgrid in rules YAML:\n%s", yaml)
	}

	// Verify that every single alert in the Alerts table appears in the generated rules YAML
	for _, a := range Alerts {
		t.Run("alert_"+a.Name, func(t *testing.T) {
			alertHeader := "- alert: Offgrid_" + a.Name
			if !strings.Contains(yaml, alertHeader) {
				t.Errorf("alert %q not found in generated rules YAML", alertHeader)
			}
			severityEntry := "severity: " + a.Severity
			if !strings.Contains(yaml, severityEntry) {
				t.Errorf("severity %q for alert %q not found in rules YAML", a.Severity, a.Name)
			}
			exprEntry := "offgrid_alert_active{alert=\"" + a.Name + "\"} == 1"
			if !strings.Contains(yaml, exprEntry) {
				t.Errorf("expression for alert %q not found in rules YAML", a.Name)
			}
			runbookEntry := "runbook: \"" + a.Runbook() + "\""
			if !strings.Contains(yaml, runbookEntry) {
				t.Errorf("runbook link for alert %q not found in rules YAML", a.Name)
			}
		})
	}
}
