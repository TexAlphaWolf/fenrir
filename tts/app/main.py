"""Fenrir TTS service.

A small HTTP service that turns English text into Ogg/Opus audio with Kokoro.
The audio is 48 kHz with 20 ms Opus frames, exactly what a Discord voice
connection expects, so the bot forwards the packets without re-encoding.

Endpoints:
    GET  /health          -> service status
    GET  /v1/voices       -> available English voices
    POST /v1/synthesize   -> audio/ogg
"""

from __future__ import annotations

import asyncio
import logging
import os
import time
from contextlib import asynccontextmanager

from fastapi import FastAPI, HTTPException
from fastapi.responses import Response
from pydantic import BaseModel, Field

from .engine import Engine, EngineError
from .text import clean_text

logging.basicConfig(
    level=os.getenv("LOG_LEVEL", "INFO").upper(),
    format="%(asctime)s %(levelname)s %(name)s: %(message)s",
)
log = logging.getLogger("fenrir.tts")

MAX_TEXT_LENGTH = 1000
engine = Engine.from_env()

# Kokoro uses every CPU core for one request, so requests run one at a time.
# On a Raspberry Pi this keeps the bot responsive instead of thrashing.
synth_lock = asyncio.Lock()


@asynccontextmanager
async def lifespan(_: FastAPI):
    await asyncio.to_thread(engine.load)
    log.info("model loaded: %s, %d English voices", engine.model_name, len(engine.voices))
    yield


app = FastAPI(title="Fenrir TTS", version="1.0.0-beta.2", lifespan=lifespan)


class SynthesizeRequest(BaseModel):
    text: str = Field(min_length=1, max_length=MAX_TEXT_LENGTH)
    voice: str = Field(default="am_fenrir", max_length=32)
    speed: float = Field(default=1.0, ge=0.5, le=2.0)


@app.get("/health")
async def health() -> dict:
    return {"status": "ok" if engine.loaded else "loading", "model": engine.model_name}


@app.get("/v1/voices")
async def voices() -> dict:
    return {"voices": engine.voices}


@app.post(
    "/v1/synthesize",
    response_class=Response,
    responses={200: {"content": {"audio/ogg": {}}}},
)
async def synthesize(req: SynthesizeRequest) -> Response:
    if req.voice not in engine.voices:
        raise HTTPException(status_code=422, detail=f"unknown voice {req.voice!r}")

    text = clean_text(req.text)
    if not text:
        raise HTTPException(status_code=422, detail="nothing to read after cleaning the text")

    started = time.perf_counter()
    async with synth_lock:
        try:
            audio = await asyncio.to_thread(engine.synthesize_ogg, text, req.voice, req.speed)
        except EngineError as exc:
            log.error("synthesis failed: %s", exc)
            raise HTTPException(status_code=500, detail="synthesis failed") from exc

    log.info(
        "synthesized %d chars with %s in %.2fs (%d bytes)",
        len(text), req.voice, time.perf_counter() - started, len(audio),
    )
    return Response(content=audio, media_type="audio/ogg")
