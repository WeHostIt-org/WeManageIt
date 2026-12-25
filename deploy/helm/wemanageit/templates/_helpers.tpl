{{- define "wemanageit.name" -}}{{ .Release.Name }}-wemanageit{{- end -}}
{{- define "wemanageit.labels" -}}
app.kubernetes.io/name: wemanageit
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end -}}
{{- define "wemanageit.databaseSecret" -}}
{{- if .Values.core.databaseSecret -}}{{ .Values.core.databaseSecret }}{{- else -}}{{ include "wemanageit.name" . }}-database{{- end -}}
{{- end -}}
{{- define "wemanageit.valkeySecret" -}}
{{- if .Values.valkey.passwordSecret -}}{{ .Values.valkey.passwordSecret }}{{- else -}}{{ include "wemanageit.name" . }}-valkey{{- end -}}
{{- end -}}
{{- define "wemanageit.valkeyAddress" -}}
{{- if .Values.valkey.address -}}{{ .Values.valkey.address }}{{- else -}}{{ include "wemanageit.name" . }}-valkey:6379{{- end -}}
{{- end -}}
{{- /* An image from the values: named, and by digest unless tags are allowed. */ -}}
{{- define "wemanageit.image" -}}
{{- $image := index .values .name -}}
{{- if not $image }}{{ fail (printf "Set image.%s to your release's image with its digest" .name) }}{{ end -}}
{{- if not (or .values.allowTags (contains "@sha256:" $image)) }}{{ fail (printf "image.%s has no @sha256: digest; add it, or set image.allowTags" .name) }}{{ end -}}
{{- $image -}}
{{- end -}}
