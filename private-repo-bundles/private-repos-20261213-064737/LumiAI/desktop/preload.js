const { contextBridge, ipcRenderer } = require("electron");
contextBridge.exposeInMainWorld("toxic", {
  on: (ch, fn) => ipcRenderer.on(ch, (_e, d) => fn(d)),
  openLogs: () => ipcRenderer.invoke("open-logs"),
  openData: () => ipcRenderer.invoke("open-data"),
  retry: () => ipcRenderer.invoke("retry"),
  openVtuber: (opts) => ipcRenderer.invoke("open-vtuber", opts),
  lumiConnect: Object.freeze({
    request: request => ipcRenderer.invoke("lumi-connect", "request", request),
    status: () => ipcRenderer.invoke("lumi-connect", "status"),
    signIn: account_id => ipcRenderer.invoke("lumi-connect", "sign_in", { account_id }),
    selectAccount: account_id => ipcRenderer.invoke("lumi-connect", "select_account", { account_id }),
    listModels: account_id => ipcRenderer.invoke("lumi-connect", "list_models", { account_id }),
    disconnect: account_id => ipcRenderer.invoke("lumi-connect", "disconnect", { account_id }),
    configure: settings => ipcRenderer.invoke("lumi-connect", "configure", { settings }),
    cancel: () => ipcRenderer.invoke("lumi-connect", "cancel"),
    manageUsage: () => ipcRenderer.invoke("lumi-connect", "manage_usage"),
    acknowledgeWelcome: () => ipcRenderer.invoke("lumi-connect", "acknowledge_welcome"),
  }),
});
