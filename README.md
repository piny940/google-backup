# Google Backup

## テスト

```sh
docker compose up -d
gcloud auth application-default login --client-id-file=google_client_credential.json  --scopes=https://www.googleapis.com/auth/drive,https://www.googleapis.com/auth/cloud-platform
```

して

```sh
go test ./...
```
