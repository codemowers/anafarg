{{- define "anafarg.name" -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "anafarg.selector" -}}
app.kubernetes.io/name: anafarg
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "anafarg.image" -}}
{{- if and .Values.imageRegistry (not (contains "/" .Values.image)) -}}
{{- printf "%s/%s" (trimSuffix "/" .Values.imageRegistry) .Values.image -}}
{{- else -}}
{{- .Values.image -}}
{{- end -}}
{{- end -}}

{{- define "anafarg.host" -}}
{{- default (include "anafarg.name" .) .Values.ingress.host -}}
{{- end -}}

{{- define "anafarg.uri" -}}
{{- if .Values.oidc.uri -}}
{{- trimSuffix "/" .Values.oidc.uri -}}
{{- else if .Values.ingress.enabled -}}
{{- printf "https://%s" (include "anafarg.host" .) -}}
{{- else -}}
{{- fail "Set oidc.uri when OIDC is enabled without the chart's Ingress" -}}
{{- end -}}
{{- end -}}
