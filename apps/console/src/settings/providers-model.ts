import type {
  MessageStatus,
  ProviderCapability,
  ProviderCapabilityState,
  ProviderCredentials,
  ProviderEventRoute,
  ProviderEventType,
} from "../api/index.ts";
import { PROVIDERS_SETTINGS_PATH } from "./settings-model.ts";

export const CONNECT_PROVIDER_PATH = `${PROVIDERS_SETTINGS_PATH}/connect`;
export const providerPath = (id: string) => `${PROVIDERS_SETTINGS_PATH}/${id}`;

export const PROVIDER_LABEL = { amazon_ses: "Amazon SES", smtp: "Generic SMTP" } as const;
export const MODE_LABEL = { observe: "Observe", send: "Send through Afluem" } as const;

export interface ProvidersSearch {
  page?: number;
}

export function parseProvidersSearch(raw: Record<string, unknown>): ProvidersSearch {
  const page = Number(raw.page);
  return Number.isInteger(page) && page > 1 ? { page } : {};
}

export type AccessTab = "terraform" | "cloudformation" | "manual";

export const ACCESS_TABS: { id: AccessTab; label: string }[] = [
  { id: "terraform", label: "Terraform" },
  { id: "cloudformation", label: "CloudFormation" },
  { id: "manual", label: "Manual" },
];

export interface ConnectSearch {
  access?: AccessTab;
}

export function parseConnectSearch(raw: Record<string, unknown>): ConnectSearch {
  const tab = ACCESS_TABS.find((t) => t.id === raw.access && t.id !== "terraform");
  return tab ? { access: tab.id } : {};
}

export const accessHref = (tab: AccessTab, scenario?: string) => {
  const query = new URLSearchParams();
  if (tab !== "terraform") query.set("access", tab);
  if (scenario) query.set("scenario", scenario);
  const text = query.toString();
  return text ? `${CONNECT_PROVIDER_PATH}?${text}` : CONNECT_PROVIDER_PATH;
};

export type ConnectStep = "access" | "verify" | "discovery" | "stream" | "waiting" | "arriving";

export const CONNECT_STEPS: ConnectStep[] = [
  "access",
  "verify",
  "discovery",
  "stream",
  "waiting",
  "arriving",
];

export const percentOf = (rate: number, digits: number) => `${(rate * 100).toFixed(digits)}%`;

export const BOUNCE_REVIEW = 0.05;
export const BOUNCE_PAUSE = 0.1;
export const COMPLAINT_REVIEW = 0.001;
export const COMPLAINT_PAUSE = 0.005;

export const count = (n: number) => n.toLocaleString("en-US");

export const clock = (iso?: string) => (iso ? iso.slice(11, 19) : "-");

export const STATUS_WORD: Record<MessageStatus, string> = {
  delivered: "Delivered",
  deferred: "Deferred",
  returned: "Returned",
};

export const ROUTE_LABEL: Record<ProviderEventRoute, string> = {
  sns: "SNS to SQS",
  eventbridge: "EventBridge to SQS",
};

export const CAPABILITY_LABEL: Record<ProviderCapability["id"], string> = {
  events: "Events",
  account_health: "Account health",
  identities: "Identities",
  reputation: "Reputation",
  dns_automation: "DNS automation",
  send: "Send",
  dedicated_ips: "Dedicated IPs",
};

export const CAPABILITY_WORD: Record<ProviderCapabilityState, string> = {
  on: "On",
  not_granted: "Not granted",
  not_set_up: "Not set up",
};

export const CREDENTIALS_LABEL: Record<ProviderCredentials, string> = {
  role: "Assumed role",
  instance: "This instance's role",
};

export const INSTANCE_ROLE = "afluem-instance";

const OBSERVE_ACTIONS = [
  "ses:GetAccount",
  "ses:ListEmailIdentities",
  "ses:GetEmailIdentity",
  "ses:ListConfigurationSets",
  "ses:GetConfigurationSet",
  "ses:GetConfigurationSetEventDestinations",
];

export interface Permission {
  action: string;
  capability: string;
  resource: string;
  level: string;
}

export const PERMISSIONS: Permission[] = [
  { action: "ses:GetAccount", capability: "Account health", resource: "*", level: "Read" },
  { action: "ses:ListEmailIdentities", capability: "Identities", resource: "*", level: "List" },
  { action: "ses:GetEmailIdentity", capability: "Identities", resource: "*", level: "Read" },
  {
    action: "ses:ListConfigurationSets",
    capability: "Configuration sets",
    resource: "*",
    level: "List",
  },
  {
    action: "ses:GetConfigurationSet",
    capability: "Configuration sets",
    resource: "*",
    level: "Read",
  },
  {
    action: "ses:GetConfigurationSetEventDestinations",
    capability: "Configuration sets",
    resource: "*",
    level: "Read",
  },
  { action: "cloudwatch:GetMetricData", capability: "Reputation", resource: "*", level: "Read" },
  {
    action: "route53:ListHostedZonesByName",
    capability: "Hosted zones, optional",
    resource: "*",
    level: "List",
  },
  {
    action: "sqs:ReceiveMessage",
    capability: "Event stream",
    resource: "afluem-ses-events",
    level: "Read",
  },
  {
    action: "sqs:DeleteMessage",
    capability: "Event stream",
    resource: "afluem-ses-events",
    level: "Write",
  },
  {
    action: "sqs:GetQueueAttributes",
    capability: "Event stream",
    resource: "afluem-ses-events",
    level: "Read",
  },
  {
    action: "ses:Send*, Create*, Put*, Delete*",
    capability: "Send or change",
    resource: "-",
    level: "Not granted",
  },
];

const trustHcl = (principal: string, externalId: string) => `resource "aws_iam_role" "afluem" {
  name = "afluem-observe"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { AWS = "${principal}" }
      Action    = "sts:AssumeRole"
      Condition = { StringEquals = { "sts:ExternalId" = "${externalId}" } }
    }]
  })
}

`;

const policyHcl = (role: string) => `resource "aws_iam_role_policy" "afluem_observe" {
  name = "afluem-observe"
  role = ${role}
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid    = "AccountAndIdentities"
        Effect = "Allow"
        Action = [
${OBSERVE_ACTIONS.map((a) => `          "${a}",`).join("\n")}
        ]
        Resource = "*"
      },
      {
        Sid      = "Reputation"
        Effect   = "Allow"
        Action   = ["cloudwatch:GetMetricData"]
        Resource = "*"
      },
      {
        Sid      = "HostedZones"
        Effect   = "Allow"
        Action   = ["route53:ListHostedZonesByName"]
        Resource = "*"
      },
    ]
  })
}
`;

export const accessHcl = (
  credentials: ProviderCredentials,
  principal: string,
  externalId: string,
) =>
  credentials === "role"
    ? `${trustHcl(principal, externalId)}${policyHcl("aws_iam_role.afluem.id")}
output "afluem_role_arn" {
  value = aws_iam_role.afluem.arn
}
`
    : policyHcl(`"${INSTANCE_ROLE}"`);

export const trustJson = (principal: string, externalId: string) => `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": { "AWS": "${principal}" },
      "Action": "sts:AssumeRole",
      "Condition": { "StringEquals": { "sts:ExternalId": "${externalId}" } }
    }
  ]
}`;

export const POLICY_JSON = `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "AccountAndIdentities",
      "Effect": "Allow",
      "Action": [
${OBSERVE_ACTIONS.map((a) => `        "${a}"`).join(",\n")}
      ],
      "Resource": "*"
    },
    {
      "Sid": "Reputation",
      "Effect": "Allow",
      "Action": ["cloudwatch:GetMetricData"],
      "Resource": "*"
    },
    {
      "Sid": "HostedZones",
      "Effect": "Allow",
      "Action": ["route53:ListHostedZonesByName"],
      "Resource": "*"
    }
  ]
}`;

const TEMPLATE_URL = "https://s3.us-east-1.amazonaws.com/afluem-templates/observe/v1/observe.yaml";

export const quickCreateUrl = (principal: string, externalId: string) =>
  `https://us-east-1.console.aws.amazon.com/cloudformation/home?region=us-east-1#/stacks/create/review?templateURL=${TEMPLATE_URL}&stackName=afluem-observe&param_ExternalId=${externalId}&param_AfluemPrincipal=${principal}`;

const QUEUE_HCL = `resource "aws_sqs_queue" "afluem_events" {
  name                      = "afluem-ses-events"
  message_retention_seconds = 1209600
  sqs_managed_sse_enabled   = true
}

`;

const READ_HCL = `resource "aws_iam_role_policy" "afluem_events" {
  name = "afluem-events"
  role = aws_iam_role.afluem.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"]
      Resource = aws_sqs_queue.afluem_events.arn
    }]
  })
}
`;

const destinationHcl = (
  sets: string[],
  types: ProviderEventType[],
  block: string,
) => `resource "aws_sesv2_configuration_set_event_destination" "afluem" {
  for_each               = toset([${sets.map((s) => `"${s}"`).join(", ")}])
  configuration_set_name = each.key
  event_destination_name = "afluem"

  event_destination {
    enabled = true
    matching_event_types = [
      ${types
        .slice(0, 5)
        .map((t) => `"${t}"`)
        .join(", ")},
      ${types
        .slice(5)
        .map((t) => `"${t}"`)
        .join(", ")},
    ]
${block}
  }
}

`;

export function streamHcl(
  route: ProviderEventRoute,
  account: string,
  sets: string[],
  types: ProviderEventType[],
) {
  if (route === "sns") {
    return `${QUEUE_HCL}resource "aws_sns_topic" "afluem_events" {
  name = "afluem-ses-events"
}

resource "aws_sns_topic_policy" "afluem_events" {
  arn = aws_sns_topic.afluem_events.arn
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ses.amazonaws.com" }
      Action    = "sns:Publish"
      Resource  = aws_sns_topic.afluem_events.arn
      Condition = { StringEquals = { "AWS:SourceAccount" = "${account}" } }
    }]
  })
}

resource "aws_sns_topic_subscription" "afluem_events" {
  topic_arn            = aws_sns_topic.afluem_events.arn
  protocol             = "sqs"
  endpoint             = aws_sqs_queue.afluem_events.arn
  raw_message_delivery = true
}

resource "aws_sqs_queue_policy" "afluem_events" {
  queue_url = aws_sqs_queue.afluem_events.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "sns.amazonaws.com" }
      Action    = "sqs:SendMessage"
      Resource  = aws_sqs_queue.afluem_events.arn
      Condition = { ArnEquals = { "aws:SourceArn" = aws_sns_topic.afluem_events.arn } }
    }]
  })
}

${destinationHcl(
  sets,
  types,
  `    sns_destination {
      topic_arn = aws_sns_topic.afluem_events.arn
    }`,
)}${READ_HCL}`;
  }
  return `${QUEUE_HCL}data "aws_cloudwatch_event_bus" "default" {
  name = "default"
}

resource "aws_cloudwatch_event_rule" "afluem_events" {
  name           = "afluem-ses-events"
  event_bus_name = data.aws_cloudwatch_event_bus.default.name
  event_pattern  = jsonencode({ source = ["aws.ses"] })
}

resource "aws_cloudwatch_event_target" "afluem_events" {
  rule = aws_cloudwatch_event_rule.afluem_events.name
  arn  = aws_sqs_queue.afluem_events.arn
}

resource "aws_sqs_queue_policy" "afluem_events" {
  queue_url = aws_sqs_queue.afluem_events.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "events.amazonaws.com" }
      Action    = "sqs:SendMessage"
      Resource  = aws_sqs_queue.afluem_events.arn
      Condition = { ArnEquals = { "aws:SourceArn" = aws_cloudwatch_event_rule.afluem_events.arn } }
    }]
  })
}

${destinationHcl(
  sets,
  types,
  `    event_bridge_destination {
      event_bus_arn = data.aws_cloudwatch_event_bus.default.arn
    }`,
)}${READ_HCL}`;
}

export const queueUrlOf = (region: string, account: string) =>
  `https://sqs.${region}.amazonaws.com/${account}/afluem-ses-events`;

export const simulatorCommand = (
  region: string,
  from: string,
  set: string,
) => `aws sesv2 send-email \\
  --region ${region} \\
  --from-email-address ${from} \\
  --destination ToAddresses=success@simulator.amazonses.com \\
  --content 'Simple={Subject={Data=Afluem},Body={Text={Data=First event}}}' \\
  --configuration-set-name ${set}`;
