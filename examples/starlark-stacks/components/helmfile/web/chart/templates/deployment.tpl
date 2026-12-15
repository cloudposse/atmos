apiVersion: apps/v1
kind: Deployment
metadata:
  name: storefront
  annotations:
    storefront/cluster: {{ .Values.clusterName | quote }}
spec:
  replicas: {{ .Values.replicas }}
  selector:
    matchLabels:
      app: storefront
  template:
    metadata:
      labels:
        app: storefront
    spec:
      containers:
        - name: web
          image: nginxinc/nginx-unprivileged:1.27-alpine
          ports:
            - containerPort: 8080
