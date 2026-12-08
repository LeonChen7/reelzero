#!/usr/bin/env bash
# Create the object-storage bucket and allow anonymous reads, so browsers can
# load videos and covers directly. Safe to run repeatedly.
# Uses curl's built-in SigV4 signing (curl >= 7.75, shipped with macOS).
set -euo pipefail

ENDPOINT="${S3_ENDPOINT:-http://127.0.0.1:9000}"
BUCKET="${S3_BUCKET:-reelzero}"
AUTH="${S3_ACCESS_KEY:-reelzero}:${S3_SECRET_KEY:-reelzero-secret}"
SIGV4="aws:amz:${S3_REGION:-us-east-1}:s3"

for i in $(seq 1 30); do
  curl -fsS -o /dev/null "$ENDPOINT/minio/health/live" && break
  [[ $i == 30 ]] && { echo "object storage at $ENDPOINT is not up (make infra-up)" >&2; exit 1; }
  sleep 1
done

code=$(curl -s -o /tmp/storage-init.out -w '%{http_code}' --aws-sigv4 "$SIGV4" --user "$AUTH" -X PUT "$ENDPOINT/$BUCKET")
case "$code" in
  200) echo "bucket $BUCKET created" ;;
  409) echo "bucket $BUCKET already exists" ;;
  *) echo "creating bucket failed: HTTP $code"; cat /tmp/storage-init.out; exit 1 ;;
esac

policy=$(cat <<JSON
{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::$BUCKET/*"]}]}
JSON
)
code=$(curl -s -o /tmp/storage-init.out -w '%{http_code}' --aws-sigv4 "$SIGV4" --user "$AUTH" \
  -X PUT -H 'Content-Type: application/json' --data "$policy" "$ENDPOINT/$BUCKET?policy")
if [[ "$code" != 204 && "$code" != 200 ]]; then
  echo "setting the public-read policy failed: HTTP $code"; cat /tmp/storage-init.out; exit 1
fi
echo "objects in $BUCKET are publicly readable at ${S3_PUBLIC_BASE_URL:-http://localhost:9000/$BUCKET}/<key>"
