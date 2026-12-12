{{- define "tensorleap.pythonPackages.enabled" -}}
{{- $packages := (.Values.global).pythonPackages | default dict -}}
{{- if and $packages.enabled $packages.path -}}true{{- end -}}
{{- end -}}

{{- define "tensorleap.pythonPackages.volumeMount" -}}
- name: python-packages
  mountPath: {{ .Values.global.pythonPackages.path }}
  readOnly: true
{{- end -}}

{{- define "tensorleap.pythonPackages.volume" -}}
{{- $packages := .Values.global.pythonPackages -}}
- name: python-packages
{{- if $packages.existingClaim }}
  persistentVolumeClaim:
    claimName: {{ $packages.existingClaim }}
    readOnly: true
{{- else }}
  hostPath:
    path: {{ $packages.hostPath | default $packages.path }}
    type: DirectoryOrCreate
{{- end }}
{{- end -}}
