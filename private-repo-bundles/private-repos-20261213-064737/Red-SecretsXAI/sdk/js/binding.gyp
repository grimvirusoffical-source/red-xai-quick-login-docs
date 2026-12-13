{
  "targets": [{
    "target_name": "rsx",
    "sources": ["src/rsx_napi.cpp"],
    "include_dirs": [
      "<!@(node -p \"require('node-addon-api').include\")",
      "../../core/include"
    ],
    "libraries": ["-L<(module_root_dir)/../../core/build", "-lrsx", "-Wl,-rpath,<(module_root_dir)/../../core/build"],
    "cflags!": ["-fno-exceptions"],
    "cflags_cc!": ["-fno-exceptions"],
    "cflags_cc": ["-fexceptions"],
    "defines": ["NAPI_CPP_EXCEPTIONS"]
  }]
}
