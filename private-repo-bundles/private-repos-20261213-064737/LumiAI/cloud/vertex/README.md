# LumiImageGen / LumiAudio on Vertex AI (ready to run, NOT submitted)

Nothing here has been run and it spends nothing until you do it yourself. It uses the same trainer code as the app
(`python -m toxicai.lumi.cloud_train`) on a cloud job zip that the app exports (Training -> Train -> where=cloud).

Status 2026-10-15: billing ACTIVE, Vertex AI API enabled, quota = 1 preemptible (spot) T4 in us-central1 (L4 quota not granted). Budget "LumiAI GPU training" $20/mo with 25/50/90/100% alerts created.
Fix it in Cloud Console -> Billing -> pay the balance / update the card, then enable the Vertex AI API.
Also request GPU quota: "Custom model training Nvidia L4 GPUs per region" >= 1 in us-central1.

Rough cost (on-demand g2-standard-8 + 1x L4, us-central1, ~$1/h):
- LumiImageGen SDXL LoRA, 300 images, 2000 steps at 768px: about 1.5-2 h
- LumiAudio MusicGen-small LoRA, 1 h of audio, 2000 steps: about 1 h

Run (after billing is fixed):
    gsutil cp ~/LumiAI/data/lumi/cloud_jobs/<job>.zip gs://lumi-ai-reviews-c046c0-lumi/cloud_jobs/
    sed "s#JOB_ZIP#<job>.zip#" job.yaml > /tmp/job.yaml
    gcloud ai custom-jobs create --region=us-central1 --display-name=lumi-train --config=/tmp/job.yaml
The finished model zip lands in gs://lumi-ai-reviews-c046c0-lumi/models/ and the app's cloud sync imports it.
REPO_URL = the git URL of this repo (private repos need a token in Secret Manager).
