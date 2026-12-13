"""grim's own trainable model families: LumiAudio, LumiImageGen, LumiChat.

Each family = an open base model + adapters/checkpoints trained on YOUR data, saved as numbered versions
(LumiAudio-v1, v2, ...) in data/lumi/models with a model.json (base, licence, dataset manifest, metrics, date).
"""
FAMILY_NAMES = ("LumiAudio", "LumiImageGen", "LumiChat")
