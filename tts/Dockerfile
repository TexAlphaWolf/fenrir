# syntax=docker/dockerfile:1
FROM python:3.13-slim-trixie

# ffmpeg encodes Kokoro's audio to Ogg/Opus for Discord.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10002 --create-home tts

WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY app ./app
RUN mkdir -p /app/models && chown tts /app/models

USER tts
ENV MODEL_DIR=/app/models \
    KOKORO_MODEL=fp32 \
    PYTHONUNBUFFERED=1
EXPOSE 8000

# The model (~310 MB) is downloaded on the first start, hence the long start period.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10m --retries=3 \
  CMD python -c "import sys, urllib.request; sys.exit(0 if b'\"ok\"' in urllib.request.urlopen('http://127.0.0.1:8000/health', timeout=4).read() else 1)"

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
