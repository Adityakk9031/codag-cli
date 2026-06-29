package cmd

import (
	"context"
	"errors"
	"net"
	osexec "os/exec"

	"github.com/codag-megalith/codag-cli/internal/api"
)

func addTelemetryError(props map[string]any, err error) {
	if err == nil {
		return
	}

	code := "unknown"
	var httpErr *api.HTTPError
	var billingErr *api.BillingError
	var exitErr *osexec.ExitError
	var netErr net.Error

	switch {
	case errors.Is(err, api.ErrUnauthenticated):
		code = "unauthenticated"
	case errors.Is(err, api.ErrQuotaExceeded):
		code = "quota_exceeded"
	case errors.Is(err, api.ErrOverloaded):
		code = "overloaded"
	case errors.As(err, &httpErr):
		code = "http_error"
		props["http_status"] = httpErr.Status
	case errors.As(err, &billingErr):
		code = "billing_required"
		props["has_upgrade_path"] = billingErr.UpgradePath != ""
	case errors.Is(err, api.ErrBillingRequired):
		code = "billing_required"
	case errors.As(err, &exitErr):
		code = "child_exit"
		props["exit_code"] = exitErr.ExitCode()
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, context.Canceled):
		code = "canceled"
	case errors.As(err, &netErr):
		if netErr.Timeout() {
			code = "network_timeout"
		} else {
			code = "network_error"
		}
	}

	props["error_code"] = code
}
