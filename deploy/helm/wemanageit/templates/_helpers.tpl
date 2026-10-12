{{- define "wemanageit.name" -}}{{ .Release.Name }}-wemanageit{{- end -}}
{{- define "wemanageit.labels" -}}
app.kubernetes.io/name: wemanageit
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end -}}
{{- define "wemanageit.databaseSecret" -}}
{{- if .Values.core.databaseSecret -}}{{ .Values.core.databaseSecret }}{{- else -}}{{ include "wemanageit.name" . }}-database{{- end -}}
{{- end -}}
