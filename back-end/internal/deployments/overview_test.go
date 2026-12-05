package deployments

import "testing"

func TestDeriveStatus(t *testing.T) {
	brief := func(status Status) *DeploymentBrief { return &DeploymentBrief{Status: status} }
	services := func(states ...string) []ServiceState {
		out := make([]ServiceState, 0, len(states))
		for _, state := range states {
			out = append(out, ServiceState{Name: "svc", State: state})
		}
		return out
	}
	cases := []struct {
		name string
		in   StatusInput
		want string
	}{
		{"paused wins over everything", StatusInput{RuntimeState: "paused", Last: brief(StatusFailed)}, StatePaused},
		{"queued deployment", StatusInput{RuntimeState: "running", Last: brief(StatusQueued)}, StateDeploying},
		{"running deployment", StatusInput{RuntimeState: "running", Last: brief(StatusRunning), HasCurrent: true}, StateDeploying},
		{"waiting for confirmation", StatusInput{RuntimeState: "running", Last: brief(StatusAwaitingConfirmation)}, StateNeedsConfirmation},
		{"last deployment failed", StatusInput{RuntimeState: "running", Last: brief(StatusFailed), HasCurrent: true, Services: services(ServiceHealthy)}, StateFailed},
		{"never deployed", StatusInput{RuntimeState: "running"}, StateNoDeployments},
		{"deployed but no samples", StatusInput{RuntimeState: "running", Last: brief(StatusSucceeded), HasCurrent: true}, StateUnknown},
		{"all healthy", StatusInput{RuntimeState: "running", Last: brief(StatusSucceeded), HasCurrent: true, Services: services(ServiceHealthy, ServiceHealthy)}, StateHealthy},
		{"one unhealthy", StatusInput{RuntimeState: "running", Last: brief(StatusSucceeded), HasCurrent: true, Services: services(ServiceHealthy, ServiceUnhealthy)}, StateDegraded},
		{"one crashed", StatusInput{RuntimeState: "running", Last: brief(StatusSucceeded), HasCurrent: true, Services: services(ServiceFailed)}, StateDegraded},
		{"still starting", StatusInput{RuntimeState: "running", Last: brief(StatusSucceeded), HasCurrent: true, Services: services(ServiceHealthy, ServiceStarting)}, StateStarting},
	}
	for _, tc := range cases {
		if got := DeriveStatus(tc.in); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestServiceStateFor(t *testing.T) {
	cases := []struct{ status, health, runtime, want string }{
		{"running", "", "running", ServiceHealthy},
		{"running", "healthy", "running", ServiceHealthy},
		{"running", "unhealthy", "running", ServiceUnhealthy},
		{"running", "starting", "running", ServiceStarting},
		{"restarting", "", "running", ServiceUnhealthy},
		{"exited", "", "running", ServiceFailed},
		{"exited", "", "paused", ServiceStopped},
	}
	for _, tc := range cases {
		if got := ServiceStateFor(tc.status, tc.health, tc.runtime); got != tc.want {
			t.Errorf("%s/%s/%s: got %s, want %s", tc.status, tc.health, tc.runtime, got, tc.want)
		}
	}
}
