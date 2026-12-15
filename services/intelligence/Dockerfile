# Build context is the repo root, like the Go services, so the model file and the
# app package arrive with one COPY each.
FROM python:3.12-slim

WORKDIR /app

# Dependencies first, so a code change does not re-download xgboost.
COPY services/intelligence/requirements.txt ./requirements.txt
RUN pip install --no-cache-dir -r requirements.txt

COPY services/intelligence/app ./app
COPY services/intelligence/model ./model

# The service refuses the development secret in production, so APP_ENV stays
# unset here and Render supplies the real one.
ENV PORT=8083 \
    LINK_MODEL_PATH=/app/model/links-v1.json \
    PYTHONUNBUFFERED=1

RUN useradd --create-home --shell /usr/sbin/nologin appuser
USER appuser

EXPOSE 8083
# The port is whatever PORT says, so a host that assigns one (Render does) is obeyed.
HEALTHCHECK --interval=30s --timeout=3s --start-period=20s --retries=3 \
    CMD python -c "import os,sys,urllib.request; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:%s/health' % os.environ.get('PORT','8083'), timeout=3).status == 200 else 1)"

# --factory: the app is built at startup, so a bad setting fails the boot instead
# of the first request.
CMD ["sh", "-c", "exec uvicorn app.api:create_app --factory --host 0.0.0.0 --port ${PORT:-8083}"]
