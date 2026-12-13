"use strict";
// the bridge: the UI tells the shell which theme it chose (dark/system/light), and hands a value to
// the system clipboard, which the shell clears again after `seconds` if it still holds that value
const { contextBridge, ipcRenderer } = require("electron");
contextBridge.exposeInMainWorld("quicklaunchDesktop", {
  setTheme: (t) => ipcRenderer.send("ql-theme", String(t)),
  copySecret: (text, seconds) => ipcRenderer.send("ql-copy-secret", String(text), Number(seconds) || 30),
});
