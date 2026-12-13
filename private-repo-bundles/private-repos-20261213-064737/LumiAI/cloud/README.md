# Free cloud helpers for LumiAI

These notebooks run on **your** free GPU quota (Google Colab or Kaggle). LumiAI never signs up or stores
cloud credentials for you. Export a dataset zip from Train / Library on your PC, upload it here, run, then
download the results (LoRA `.safetensors`, images, audio) back into `%USERPROFILE%\LumiAI\data`.

| File | Purpose |
|------|---------|
| `colab_train_lora.ipynb` | LoRA fine-tune of SDXL / Animagine on Colab free GPU |
| `kaggle_train_lora.ipynb` | Same for Kaggle |
| `colab_generate.ipynb` | Image / short video generation when your PC VRAM is short |

Optional: set a Hugging Face token in the notebook secrets to push/pull models to *your* HF account.
