FROM python:3.13-slim@sha256:e48f59cdba69a3cbd9ed2cf0f348d90d45a8d350d98134cf1070bc106ee9ed90


WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

COPY --chmod=0444 spike/requirements.lock /app/requirements.lock
RUN python -m pip install --no-cache-dir --require-hashes -r /app/requirements.lock \
    && rm -rf /etc/ssl/certs /usr/local/share/ca-certificates \
    && mkdir -p /etc/ssl/certs \
    && find /usr/local/lib/python3.13/site-packages -path '*/certifi/cacert.pem' -delete

ARG SOURCE_REVISION=development
LABEL org.opencontainers.image.title="Anafarg" \
    org.opencontainers.image.description="Prometheus metric discovery and automatic charts" \
    org.opencontainers.image.revision=$SOURCE_REVISION


COPY --chmod=0444 spike/server.py spike/oidc.py spike/index.html /app/
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8787/healthz', timeout=2)"
ENTRYPOINT ["python", "/app/server.py"]
CMD ["--host", "::"]
