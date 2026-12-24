#!/usr/bin/env bash

# regenerated generated mocks

set -euo pipefail

cd "do"

go install -mod=readonly go.uber.org/mock/mockgen@latest

mockgen -source account.go -package=mocks AccountService > mocks/AccountService.go
mockgen -source actions.go -package=mocks ActionService > mocks/ActionService.go
mockgen -source ads.go -package=mocks ADSService > mocks/ADSService.go
mockgen -source apps.go -package=mocks AppsService > mocks/AppsService.go
mockgen -source balance.go -package=mocks BalanceService > mocks/BalanceService.go
mockgen -source billing_history.go -package=mocks BillingHistoryService > mocks/BillingHistoryService.go
mockgen -source cdns.go -package=mocks CDNsService > mocks/CDNsService.go
mockgen -source certificates.go -package=mocks CertificateSservice > mocks/CertificatesService.go
mockgen -source databases.go -package=mocks DatabasesService > mocks/DatabasesService.go
mockgen -source domains.go -package=mocks DomainService > mocks/DomainService.go
mockgen -source droplet_actions.go -package=mocks DropletActionsService > mocks/DropletActionService.go
mockgen -source droplet_autoscale.go -package=mocks DropletAutoscaleService > mocks/DropletAutoscaleService.go
mockgen -source droplets.go -package=mocks DropletsService > mocks/DropletsService.go
mockgen -source vpc_nat_gateways.go -package=mocks VPCNATGatewaysService > mocks/VPCNATGatewaysService.go
mockgen -source firewalls.go -package=mocks FirewallsService > mocks/FirewallsService.go
mockgen -source image_actions.go -package=mocks ImageActionsService > mocks/ImageActionsService.go
mockgen -source images.go -package=mocks ImageService > mocks/ImageService.go
mockgen -source invoices.go -package=mocks InvoicesService > mocks/InvoicesService.go
mockgen -source kubernetes.go -package=mocks KubernetesService > mocks/KubernetesService.go
mockgen -source load_balancers.go -package=mocks LoadBalancersService > mocks/LoadBalancersService.go
mockgen -source oauth.go -package=mocks OAuthService > mocks/OAuthService.go
mockgen -source projects.go -package=mocks ProjectsService > mocks/ProjectsService.go
mockgen -source regions.go -package=mocks RegionsService > mocks/RegionsService.go
mockgen -source registry.go -package=mocks RegistryService > mocks/RegistryService.go
mockgen -source snapshots.go -package=mocks SnapshotsService > mocks/SnapshotsService.go
mockgen -source sizes.go -package=mocks SizesService > mocks/SizesService.go
mockgen -source sshkeys.go -package=mocks KeysService > mocks/KeysService.go
mockgen -source tags.go -package=mocks TagsService > mocks/TagsService.go
mockgen -source uptime_checks.go -package=mocks UptimeChecksService > mocks/UptimeChecksService.go
mockgen -source volume_actions.go -package=mocks VolumeActionsService > mocks/VolumeActionsService.go
mockgen -source volumes.go -package=mocks VolumesService > mocks/VolumesService.go
mockgen -source vpcs.go -package=mocks VPCsService > mocks/VPCsService.go
mockgen -source 1_clicks.go -package=mocks OneClickService > mocks/OneClickService.go
mockgen -source ../pkg/runner/runner.go -package=mocks Runner > mocks/Runner.go
mockgen -source ../pkg/listen/listen.go -package=mocks Listen > mocks/Listen.go
mockgen -source ../pkg/terminal/terminal.go -package=mocks Terminal > mocks/Terminal.go
mockgen -source monitoring.go -package=mocks MonitoringService > mocks/MonitoringService.go
mockgen -source reserved_ip_actions.go -package=mocks ReservedIPActionsService > mocks/ReservedIPActionsService.go
mockgen -source reserved_ips.go -package=mocks ReservedIPsService > mocks/ReservedIPsService.go
mockgen -source serverless.go -package=mocks ServerlessService > mocks/ServerlessService.go
mockgen -source partner_network_connect.go  -package=mocks PartnerAttachmentsService > mocks/PartnerAttachmentsService.go
mockgen -source spaces_keys.go -package=mocks SpacesKeysService > mocks/SpacesKeysService.go
mockgen -source gradientai.go -package=mocks AgentPlatformService > mocks/AgentPlatformService.go
mockgen -source harbor.go -package=mocks HarborService > mocks/HarborService.go
mockgen -source simulated_users.go -package=mocks SimulatedUserService > mocks/SimulatedUserService.go
mockgen -source inference.go -package=mocks InferenceService > mocks/InferenceService.go
mockgen -source insights.go -package=mocks InsightsService > mocks/InsightsService.go
mockgen -source nfs.go -package=mocks NfsService > mocks/NfsService.go
mockgen -source nfs_actions.go -package=mocks NfsActionsService > mocks/NfsActionsService.go
mockgen -source microvms.go -package=mocks MicroVMsService > mocks/MicroVMsService.go
mockgen -source security.go -package=mocks SecurityService > mocks/SecurityService.go
mockgen -source secrets.go -package=mocks SecretsService > mocks/SecretsService.go
mockgen -source vector_databases.go -package=mocks VectorDBsService > mocks/VectorDBsService.go
mockgen -source agents.go -package=mocks HostedAgentsService > mocks/HostedAgentsService.go
mockgen -source agent_triggers.go -package=mocks HostedAgentTriggersService > mocks/HostedAgentTriggersService.go
mockgen -source prepayment.go -package=mocks PrepaymentService > mocks/PrepaymentService.go
mockgen -source action_gateway.go -package=mocks ActionGatewayService > mocks/ActionGatewayService.go
