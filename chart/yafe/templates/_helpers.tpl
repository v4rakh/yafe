{{- define "yafe.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "yafe.selectorLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "yafe.labels" -}}
{{ include "yafe.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- define "yafe.secretName" -}}
{{- .Values.existingSecret | default (include "yafe.fullname" .) -}}
{{- end -}}

{{- define "yafe.claimName" -}}
{{- .Values.persistence.existingClaim | default (include "yafe.fullname" .) -}}
{{- end -}}

{{- define "yafe.port" -}}
{{- regexFind "[0-9]+$" (.Values.env.YAFE_HTTP_LISTEN | default ":8080") -}}
{{- end -}}

{{- define "yafe.metricsPort" -}}
{{- if eq (toString .Values.env.YAFE_METRICS_ENABLED) "true" -}}
{{- regexFind "[0-9]+$" (.Values.env.YAFE_METRICS_LISTEN | default ":9090") -}}
{{- end -}}
{{- end -}}

{{- define "yafe.authFileSecretName" -}}
{{- .Values.authFile.existingSecret | default (printf "%s-auth-file" (include "yafe.fullname" .)) -}}
{{- end -}}
