{{- define "afluem.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "afluem.name" -}}
{{- $root := index . 0 -}}
{{- $suffix := index . 1 -}}
{{- printf "%s-%s" (include "afluem.fullname" $root | trunc (int (sub 62 (len $suffix)))) $suffix | trimSuffix "-" -}}
{{- end -}}

{{- define "afluem.selector" -}}
app.kubernetes.io/name: {{ .root.Chart.Name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "afluem.labels" -}}
{{ include "afluem.selector" . }}
app.kubernetes.io/version: {{ printf "v%s" .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
app.kubernetes.io/part-of: afluem
helm.sh/chart: {{ printf "%s-%s" .root.Chart.Name .root.Chart.Version }}
{{- end -}}

{{- define "afluem.image" -}}
{{- $tag := .Values.image.tag | default (printf "v%s" .Chart.AppVersion) -}}
{{- if .Values.image.digest -}}
{{- if not (regexMatch "^sha256:[a-f0-9]{64}$" .Values.image.digest) -}}
{{- fail "image.digest must be sha256: followed by 64 hex digits, such as the digest the release notes list" -}}
{{- end -}}
{{ .Values.image.repository }}:{{ $tag }}@{{ .Values.image.digest }}
{{- else -}}
{{ .Values.image.repository }}:{{ $tag }}
{{- end -}}
{{- end -}}

{{- define "afluem.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- .Values.serviceAccount.name | default (include "afluem.fullname" .) -}}
{{- else -}}
{{- .Values.serviceAccount.name | default "default" -}}
{{- end -}}
{{- end -}}

{{- define "afluem.needsSecretKey" -}}
{{- $root := index . 0 -}}
{{- $why := index . 1 -}}
{{- if not $root.Values.secretKey.existingSecret -}}
{{- fail (printf "secretKey.existingSecret is required %s: create one with kubectl create secret generic afluem-secret-key --from-literal=key=\"$(openssl rand -base64 32)\" and pass --set secretKey.existingSecret=afluem-secret-key" $why) -}}
{{- end -}}
{{- end -}}

{{- define "afluem.validate" -}}
{{- if not (has .Values.migrations.mode (list "boot" "job")) -}}
{{- fail "migrations.mode must be boot or job" -}}
{{- end -}}
{{- if not .Values.database.existingSecret -}}
{{- fail "database.existingSecret is required: create a Secret with the PostgreSQL URL, kubectl create secret generic afluem-db --from-literal=url='postgres://afluem:...@postgres:5432/afluem', and pass --set database.existingSecret=afluem-db" -}}
{{- end -}}
{{- if not (or .Values.edge.enabled .Values.jobs.enabled .Values.delivery.enabled .Values.track.enabled) -}}
{{- fail "no role is enabled: set edge.enabled, jobs.enabled, delivery.enabled or track.enabled" -}}
{{- end -}}
{{- if and .Values.edge.enabled .Values.submissionHostname -}}
{{- include "afluem.needsSecretKey" (list . "by the edge role when submissionHostname is set, to seal its certificate") -}}
{{- end -}}
{{- if and .Values.edge.enabled .Values.edge.submission.service.enabled (not .Values.submissionHostname) (not (and .Values.hostname .Values.secretKey.existingSecret)) -}}
{{- fail "edge.submission.service.enabled needs a submission name: set submissionHostname, or hostname with secretKey.existingSecret" -}}
{{- end -}}
{{- if .Values.track.enabled -}}
{{- include "afluem.needsSecretKey" (list . "by the track role, which signs the tracking links with a key derived from it") -}}
{{- end -}}
{{- if .Values.delivery.enabled -}}
{{- include "afluem.needsSecretKey" (list . "by the delivery role, which opens the DKIM keys and seals its certificate") -}}
{{- if not .Values.hostname -}}
{{- fail "hostname is required by the delivery role: it is the name in EHLO and the MX of the inbound; set --set hostname=mail.example.com" -}}
{{- end -}}
{{- if not .Values.delivery.nodes -}}
{{- fail "delivery.nodes lists no node: add one entry per sending host, such as --set 'delivery.nodes[0].name=mta-1', and label that host afluem.com/delivery-node=mta-1" -}}
{{- end -}}
{{- $seen := dict -}}
{{- range .Values.delivery.nodes -}}
{{- if not (regexMatch "^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$" (toString .name)) -}}
{{- fail (printf "delivery.nodes name %q must be 1 to 40 lowercase letters, digits or hyphens, starting and ending with a letter or digit" (toString .name)) -}}
{{- end -}}
{{- if hasKey $seen .name -}}
{{- fail (printf "delivery.nodes lists %q twice: each node needs its own name" .name) -}}
{{- end -}}
{{- $_ := set $seen .name true -}}
{{- if and .networkInterface (not (regexMatch "^eni-[a-f0-9]{8,17}$" .networkInterface)) -}}
{{- fail (printf "delivery.nodes %s networkInterface %q is not a network interface ID, such as eni-0123456789abcdef0" .name .networkInterface) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "afluem.commonEnv" -}}
{{- $root := .root -}}
- name: AFLUEM_MODES
  value: {{ .component | quote }}
- name: AFLUEM_DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ $root.Values.database.existingSecret }}
      key: {{ $root.Values.database.key }}
{{- with $root.Values.secretKey.existingSecret }}
- name: AFLUEM_SECRET_KEY
  valueFrom:
    secretKeyRef:
      name: {{ . }}
      key: {{ $root.Values.secretKey.key }}
{{- end }}
- name: AFLUEM_PUBLIC_URL
  value: {{ $root.Values.publicUrl | quote }}
{{- with $root.Values.hostname }}
- name: AFLUEM_HOSTNAME
  value: {{ . | quote }}
{{- end }}
{{- with $root.Values.acmeEmail }}
- name: AFLUEM_ACME_EMAIL
  value: {{ . | quote }}
{{- end }}
{{- with $root.Values.submissionHostname }}
- name: AFLUEM_SUBMISSION_HOSTNAME
  value: {{ . | quote }}
{{- end }}
{{- if $root.Values.track.enabled }}
- name: AFLUEM_TRACK_TLS_ADDR
  value: ":8443"
{{- end }}
- name: AFLUEM_MIGRATE
  value: {{ eq $root.Values.migrations.mode "boot" | quote }}
- name: AFLUEM_SHUTDOWN_TIMEOUT
  value: {{ printf "%ds" (int (sub $root.Values.terminationGracePeriodSeconds 10)) | quote }}
{{- end -}}

{{- define "afluem.trustedProxiesEnv" -}}
{{- with .Values.trustedProxies }}
- name: AFLUEM_TRUSTED_PROXIES
  value: {{ join "," . | quote }}
{{- end }}
{{- end -}}

{{- define "afluem.extraEnv" -}}
{{- with .root.Values.env }}
{{ toYaml . }}
{{- end }}
{{- with .role.env }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "afluem.probes" -}}
startupProbe:
  httpGet:
    path: /readyz
    port: admin
  periodSeconds: 5
  failureThreshold: 60
livenessProbe:
  httpGet:
    path: /healthz
    port: admin
  periodSeconds: 10
readinessProbe:
  httpGet:
    path: /readyz
    port: admin
  periodSeconds: 5
{{- end -}}

{{- define "afluem.podMeta" -}}
labels:
  {{- include "afluem.selector" . | nindent 2 }}
  {{- with .root.Values.podLabels }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
  {{- with .extraLabels }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
{{- $annotations := merge (dict) (.role.podAnnotations | default dict) (.root.Values.podAnnotations | default dict) }}
{{- with $annotations }}
annotations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "afluem.podCommon" -}}
serviceAccountName: {{ include "afluem.serviceAccountName" .root }}
automountServiceAccountToken: false
terminationGracePeriodSeconds: {{ .root.Values.terminationGracePeriodSeconds }}
securityContext:
  {{- toYaml .root.Values.podSecurityContext | nindent 2 }}
{{- with .root.Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "afluem.scheduling" -}}
{{- with .role.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .role.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .role.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- if .role.topologySpreadConstraints }}
topologySpreadConstraints:
  {{- toYaml .role.topologySpreadConstraints | nindent 2 }}
{{- else if .root.Values.topologySpread.enabled }}
topologySpreadConstraints:
  {{- range list "topology.kubernetes.io/zone" "kubernetes.io/hostname" }}
  - maxSkew: {{ $.root.Values.topologySpread.maxSkew }}
    topologyKey: {{ . }}
    whenUnsatisfiable: ScheduleAnyway
    labelSelector:
      matchLabels:
        {{- include "afluem.selector" $ | nindent 8 }}
  {{- end }}
{{- end }}
{{- end -}}

{{- define "afluem.pdb" -}}
{{- if and .role.enabled .role.podDisruptionBudget.enabled }}
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{ include "afluem.name" (list .root .component) }}
  labels:
    {{- include "afluem.labels" . | nindent 4 }}
spec:
  maxUnavailable: {{ .role.podDisruptionBudget.maxUnavailable }}
  selector:
    matchLabels:
      {{- include "afluem.selector" . | nindent 6 }}
{{- end }}
{{- end -}}

{{- define "afluem.hpa" -}}
{{- if and .role.enabled .role.autoscaling.enabled }}
---
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: {{ include "afluem.name" (list .root .component) }}
  labels:
    {{- include "afluem.labels" . | nindent 4 }}
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: {{ include "afluem.name" (list .root .component) }}
  minReplicas: {{ .role.autoscaling.minReplicas }}
  maxReplicas: {{ .role.autoscaling.maxReplicas }}
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: {{ .role.autoscaling.targetCPUUtilizationPercentage }}
{{- end }}
{{- end -}}
