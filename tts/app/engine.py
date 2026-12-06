"""Kokoro model loading and audio encoding."""

from __future__ import annotations

import logging
import os
import subprocess
import urllib.request
from dataclasses import dataclass, field
from pathlib import Path

import numpy as np

log = logging.getLogger("fenrir.tts.engine")

MODEL_RELEASE = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0"
MODEL_FILES = {
    "fp32": "kokoro-v1.0.onnx",       # ~310 MB, best quality
    "int8": "kokoro-v1.0.int8.onnx",  # ~90 MB, less RAM, for small machines
}
VOICES_FILE = "voices-v1.0.bin"

# Only English voices are offered: a = American, b = British; f = female, m = male.
ENGLISH_PREFIXES = ("af_", "am_", "bf_", "bm_")


class EngineError(RuntimeError):
    """Raised when synthesis or encoding fails."""


@dataclass
class Engine:
    model_dir: Path
    variant: str = "fp32"
    voices: list[str] = field(default_factory=list)
    _kokoro: object | None = None

    @classmethod
    def from_env(cls) -> "Engine":
        variant = os.getenv("KOKORO_MODEL", "fp32").lower()
        if variant not in MODEL_FILES:
            raise ValueError(f"KOKORO_MODEL must be one of {sorted(MODEL_FILES)}, got {variant!r}")
        return cls(model_dir=Path(os.getenv("MODEL_DIR", "models")), variant=variant)

    @property
    def model_name(self) -> str:
        return MODEL_FILES[self.variant]

    @property
    def loaded(self) -> bool:
        return self._kokoro is not None

    def load(self) -> None:
        """Download the model files if needed, then load Kokoro."""
        from kokoro_onnx import Kokoro  # imported here so tests can run without the model

        self.model_dir.mkdir(parents=True, exist_ok=True)
        model_path = self._ensure(self.model_name)
        voices_path = self._ensure(VOICES_FILE)

        kokoro = Kokoro(str(model_path), str(voices_path))
        self.voices = sorted(v for v in kokoro.get_voices() if v.startswith(ENGLISH_PREFIXES))
        self._kokoro = kokoro

    def _ensure(self, name: str) -> Path:
        path = self.model_dir / name
        if path.exists() and path.stat().st_size > 0:
            return path
        url = f"{MODEL_RELEASE}/{name}"
        log.info("downloading %s (first start only)...", url)
        tmp = path.with_suffix(path.suffix + ".part")
        try:
            urllib.request.urlretrieve(url, tmp)
            tmp.replace(path)
        except Exception as exc:  # noqa: BLE001 - report any download failure clearly
            tmp.unlink(missing_ok=True)
            raise EngineError(f"could not download {url}: {exc}") from exc
        return path

    def synthesize_ogg(self, text: str, voice: str, speed: float) -> bytes:
        """Synthesize text and return Ogg/Opus bytes (48 kHz stereo, 20 ms frames)."""
        if self._kokoro is None:
            raise EngineError("model not loaded yet")

        lang = "en-gb" if voice.startswith("b") else "en-us"
        try:
            samples, sample_rate = self._kokoro.create(text, voice=voice, speed=speed, lang=lang)
        except Exception as exc:  # noqa: BLE001
            raise EngineError(f"kokoro: {exc}") from exc

        pcm = np.clip(np.asarray(samples, dtype=np.float32), -1.0, 1.0).tobytes()
        return encode_ogg_opus(pcm, sample_rate)


def encode_ogg_opus(pcm_f32: bytes, sample_rate: int) -> bytes:
    """Encode mono float32 PCM to Ogg/Opus with ffmpeg, in the format Discord voice uses."""
    cmd = [
        "ffmpeg", "-hide_banner", "-loglevel", "error",
        "-f", "f32le", "-ar", str(sample_rate), "-ac", "1", "-i", "pipe:0",
        "-ar", "48000", "-ac", "2",
        "-c:a", "libopus", "-b:a", "64k", "-frame_duration", "20", "-application", "voip",
        "-f", "ogg", "pipe:1",
    ]
    try:
        result = subprocess.run(cmd, input=pcm_f32, capture_output=True, check=True, timeout=60)
    except FileNotFoundError as exc:
        raise EngineError("ffmpeg is not installed") from exc
    except subprocess.CalledProcessError as exc:
        raise EngineError(f"ffmpeg failed: {exc.stderr.decode(errors='replace').strip()}") from exc
    except subprocess.TimeoutExpired as exc:
        raise EngineError("ffmpeg timed out") from exc
    return result.stdout
