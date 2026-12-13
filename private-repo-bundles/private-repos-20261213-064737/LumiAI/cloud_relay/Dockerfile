FROM python:3.12-slim
RUN pip install --no-cache-dir fastapi uvicorn google-cloud-storage
COPY main.py /app/main.py
WORKDIR /app
CMD exec uvicorn main:app --host 0.0.0.0 --port ${PORT:-8080}
