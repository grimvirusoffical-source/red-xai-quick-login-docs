# Toxic AI cloud worker image (RunPod Serverless). Phase 2 - not built/tested in the first cut.
FROM pytorch/pytorch:2.7.1-cuda12.6-cudnn9-runtime
WORKDIR /app
COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir -r requirements.txt runpod
COPY backend /app/backend
COPY cloud_worker/handler.py /app/handler.py
ENV PYTHONPATH=/app/backend HF_HUB_DISABLE_TELEMETRY=1
CMD ["python", "-u", "/app/handler.py"]
