#!/usr/bin/env python3
"""Shared encrypted-stream helpers. No production identity is needed to capture."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess

AGE_VERSION = "v1.3.2"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def age_version(executable):
    result = subprocess.run([executable, "--version"], capture_output=True, check=True)
    require(result.stdout.decode().strip() in (AGE_VERSION, AGE_VERSION[1:]),
            "Install the reviewed official age v1.3.2 binary before continuing")


def digest_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def write_json(path, value):
    with open(path, "x", encoding="utf-8", newline="\n") as stream:
        json.dump(value, stream, indent=2, sort_keys=True)
        stream.write("\n")
        stream.flush()
        os.fsync(stream.fileno())


def fsync_directory(path):
    """Persist directory entries on the Linux capture filesystem."""
    descriptor = os.open(path, os.O_DIRECTORY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def split_ciphertext(stream, directory, prefix, chunk_bytes, budget):
    """Write only ciphertext; bound total size and preserve free-space reserve."""
    require(re.fullmatch(r"[a-z0-9-]+", prefix) is not None, "Unsafe archive label")
    require(chunk_bytes > 0, "Chunk size must be positive")
    pieces, total_hash, total = [], hashlib.sha256(), 0
    while True:
        block = stream.read(min(1024 * 1024, chunk_bytes))
        if not block:
            break
        path = Path(directory) / f"{prefix}.age.part{len(pieces):06d}"
        part_hash, part_bytes = hashlib.sha256(), 0
        with open(path, "xb") as output:
            while block:
                require(budget["written"] + len(block) <= budget["maximum"],
                        "Encrypted byte budget exceeded; partial capture is not published")
                require(shutil.disk_usage(directory).free - len(block) >= budget["reserve"],
                        "Free disk reserve reached; partial capture is not published")
                output.write(block)
                total_hash.update(block)
                part_hash.update(block)
                part_bytes += len(block)
                total += len(block)
                budget["written"] += len(block)
                if part_bytes == chunk_bytes:
                    break
                block = stream.read(min(1024 * 1024, chunk_bytes - part_bytes))
            output.flush()
            os.fsync(output.fileno())
        pieces.append({"name": path.name, "bytes": part_bytes, "sha256": part_hash.hexdigest()})
    require(total > 0, "Empty encrypted stream")
    return {"label": prefix, "bytes": total, "sha256": total_hash.hexdigest(), "parts": pieces}


def verify_chunks(directory, manifest):
    """Reject missing, altered, duplicate, traversal, symlink, or reordered parts."""
    seen = set()
    require(manifest.get("schemaVersion") == 1, "Unsupported transfer manifest")
    require(manifest.get("captureComplete") is True, "Capture was not completed")
    labels = [archive["label"] for archive in manifest["archives"]]
    require(len(labels) >= 2 and labels[-1] == "metadata" and
            labels[:-1] == [f"filesystem-{index:03d}" for index in range(len(labels) - 1)],
            "Expected ordered filesystem archives followed by one encrypted metadata archive")
    for archive in manifest["archives"]:
        total_hash, total = hashlib.sha256(), 0
        require(archive["parts"], "Archive has no parts")
        for index, part in enumerate(archive["parts"]):
            expected = f"{archive['label']}.age.part{index:06d}"
            name = part["name"]
            require(re.fullmatch(r"[a-z0-9-]+\.age\.part[0-9]{6}", name) is not None
                    and name == expected and name not in seen, "Invalid or duplicate chunk name")
            seen.add(name)
            path = Path(directory) / name
            require(path.is_file() and not path.is_symlink(), "Missing chunk or symlink")
            h, count = hashlib.sha256(), 0
            with open(path, "rb") as stream:
                for block in iter(lambda: stream.read(1024 * 1024), b""):
                    h.update(block)
                    total_hash.update(block)
                    count += len(block)
            require(count == part["bytes"] and h.hexdigest() == part["sha256"],
                    "Chunk length or SHA-256 mismatch")
            total += count
        require(total == archive["bytes"] and total_hash.hexdigest() == archive["sha256"],
                "Whole encrypted archive length or SHA-256 mismatch")
    require(len(seen) > 0, "No encrypted archives")
    return seen
