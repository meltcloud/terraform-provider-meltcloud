package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The statuses foundry leaves a resource in when its last rollout did not finish. The API reports the
// configuration of the revision that failed, not of the one running, so these statuses are the only sign of it.
var (
	clusterFailedStatuses         = []string{"update_cancelled"}
	machinePoolFailedStatuses     = []string{"update_cancelled", "update_failed"}
	elasticNodePoolFailedStatuses = []string{"create_cancelled", "create_failed", "update_cancelled", "update_failed"}
)

// rolloutStatusDesc describes a status attribute with the given failed statuses.
func rolloutStatusDesc(subject string, failed []string) string {
	quoted := make([]string, len(failed))
	for i, status := range failed {
		quoted[i] = "`" + status + "`"
	}
	list := quoted[len(quoted)-1]
	if len(quoted) > 1 {
		list = strings.Join(quoted[:len(quoted)-1], ", ") + " or " + list
	}
	return "Status of the " + subject + ", e.g. `ready`. If it is " + list + ", the last change did not finish " +
		"rolling out, and the other attributes show the configuration of that change, not the one running."
}

// How to recover a pool, which foundry rolls out only when the configuration changes. Machines and nodes the
// failed rollout left behind block the pool's next rollout, so they come first.
const (
	machinePoolRecovery = "On the meltcloud console, first choose \"Roll out again\" for the last revision of each Machine " +
		"whose update did not finish, then for the last revision of the Machine Pool."
	elasticNodePoolRecovery = "On the meltcloud console, first force remove each cancelled or failed Elastic Node, " +
		"which skips draining it, then choose \"Roll out again\" for the last revision of the Elastic Node Pool."
)

// poolRetryDesc is added to rolloutStatusDesc on the pools.
func poolRetryDesc(recovery string) string {
	return " The next apply tries to roll it out again, but foundry does not retry an unchanged configuration, " +
		"so the apply fails until you recover the pool. " + recovery
}

func retryFailedRollout(failed []string) planmodifier.String {
	return retryFailedRolloutModifier{failed: failed}
}

// retryFailedRolloutModifier plans the status as unknown while the last rollout failed. That makes the plan
// an update even though the configuration did not change, and the update rolls the configuration out again.
type retryFailedRolloutModifier struct {
	failed []string
}

func (m retryFailedRolloutModifier) Description(ctx context.Context) string {
	return "If the last rollout failed, it is planned again."
}

func (m retryFailedRolloutModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m retryFailedRolloutModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	// Nothing to retry on create or destroy.
	if req.StateValue.IsNull() || req.StateValue.IsUnknown() || req.Plan.Raw.IsNull() {
		return
	}

	if slices.Contains(m.failed, req.StateValue.ValueString()) {
		resp.PlanValue = types.StringUnknown()
	}
}

// rolloutNotRetriedError describes a resource still in a failed status after an update. That happens when
// foundry had nothing new to roll out: the pools only roll out a revision that differs from their current one,
// and after a failed rollout the current one is the revision that failed.
func rolloutNotRetriedError(kind, status, recovery, consoleURL string) string {
	return fmt.Sprintf("The last rollout of the %s did not finish (status %s), and foundry did not roll it out again. %s %s",
		kind, status, recovery, consoleURL)
}
