/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

// WIP: scaffolding for session nest-swap upgrades. Nothing here is registered
// yet; the harness-api routes and the godo methods are not released.
//
// TODO(session-upgrade): add these commands next to the checkpoint commands in
// agent_checkpoints.go, and register them in agents.go:
//
//	doctl harness-runtime session upgrade <session> --to-config <config-id>
//	    [--when immediate|next_resume] [--force] [--wait]
//	doctl harness-runtime session upgrade get <session> <upgrade-id>
//
// They map to godo HostedAgentsService (to be added in godo):
//
//	UpgradeSession(ctx, sessionID, *HostedAgentSessionUpgradeRequest)
//	GetSessionUpgrade(ctx, sessionID, upgradeID)
//
// and to harness-api:
//
//	POST /v2/agents/sessions/{session_id}/upgrade
//	GET  /v2/agents/sessions/{session_id}/upgrades/{upgrade_id}
//
// A displayer for HostedAgentSessionUpgrade should show: upgrade_id,
// session_id, from/to config and template, swap_id, when, state
// (PENDING|RUNNING|SUCCEEDED|FAILED|ROLLED_BACK), error_message, timestamps.
