package cashier_test

import (
	"os/exec"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/process"
	"go.laravel.com/processtest"
)

func TestListenWebhookForwardsEventsWithTheLogin(t *testing.T) {
	for _, name := range []string{"cashier:listen-webhook", "cashier:list-webhook"} {
		client, _ := newApp(t, laraveltest.Env(map[string]string{
			"APP_URL":          "http://localhost:8000",
			"CHARGEBEE_REGION": "eu",
		}))
		var ran *process.Command
		processtest.New(client).Respond("chargebee *", processtest.AnswerFunc(func(cmd *process.Command) processtest.Answer {
			ran = cmd
			return processtest.Result{Output: "> Ready!\n"}
		}))

		client.Command(name).AssertSuccessful().AssertOutputContains("> Ready!")

		if ran == nil {
			t.Fatal("the Chargebee CLI didn't run")
		}
		if got, want := ran.String(), "chargebee listen --forward-to http://localhost:8000/chargebee/webhook"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		for key, want := range map[string]string{
			"CHARGEBEE_SITE":               "127",
			"CHARGEBEE_REGION":             "eu",
			"CHARGEBEE_WEBHOOK_BASIC_AUTH": "chargebee:secret",
		} {
			if got := ran.Env[key]; got != want {
				t.Errorf("got %s %q, want %q", key, got, want)
			}
		}
	}
}

func TestListenWebhookFlags(t *testing.T) {
	client, _ := newApp(t)
	processes := processtest.New(client)

	client.Command("cashier:listen-webhook --forward-to=http://localhost:3000/webhooks --events=customer_deleted").
		AssertSuccessful()

	processes.AssertRan("chargebee listen --forward-to http://localhost:3000/webhooks --events customer_deleted")
}

func TestListenWebhookWarnsWithoutARegion(t *testing.T) {
	client, _ := newApp(t, laraveltest.Env(map[string]string{"CHARGEBEE_REGION": ""}))
	processtest.New(client)

	client.Command("cashier:listen-webhook").AssertSuccessful().AssertErrorOutputContains("CHARGEBEE_REGION isn't set")
}

func TestListenWebhookFailures(t *testing.T) {
	client, _ := newApp(t, laraveltest.Env(map[string]string{"CASHIER_WEBHOOK_PASSWORD": ""}))
	client.Command("cashier:listen-webhook").AssertFailed().AssertErrorOutputContains("CASHIER_WEBHOOK_PASSWORD")

	client, _ = newApp(t)
	processtest.New(client).Respond("chargebee *", processtest.FailedToStart(exec.ErrNotFound))
	client.Command("cashier:listen-webhook").AssertFailed().AssertErrorOutputContains("npm install -g @chargebee/cli")

	client, _ = newApp(t)
	processtest.New(client).Respond("chargebee *", processtest.Result{ExitCode: 1})
	client.Command("cashier:listen-webhook").AssertFailed()
}

func TestListenWebhookForwardsToAppURLOrPort8000(t *testing.T) {
	for _, test := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"APP_URL": ""}, "http://localhost:8000/chargebee/webhook"},
		{map[string]string{"APP_URL": "", "CASHIER_PATH": "billing"}, "http://localhost:8000/billing/webhook"},
		{map[string]string{"APP_URL": "http://localhost:8443"}, "http://localhost:8443/chargebee/webhook"},
		{map[string]string{"APP_URL": "http://localhost"}, "http://localhost/chargebee/webhook"},
	} {
		client, _ := newApp(t, laraveltest.Env(test.env))
		processes := processtest.New(client)

		client.Command("cashier:listen-webhook").AssertSuccessful()

		processes.AssertRan("chargebee listen --forward-to " + test.want)
	}
}
