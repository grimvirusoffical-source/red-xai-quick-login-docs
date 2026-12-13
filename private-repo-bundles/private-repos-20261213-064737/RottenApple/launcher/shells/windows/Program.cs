// Rotten Apple launcher shell for Windows (C#, WinForms, WebView2).
//
// STATUS: compiles with the .NET 8 SDK (RottenAppleLauncher.csproj); never run on Windows.
// See ../README.md for the contract. Build: dotnet build RottenAppleLauncher.csproj -c Release
//
// Register the scheme at install time (HKCU\Software\Classes\rottenapple):
//   (Default) = "URL:Rotten Apple"; "URL Protocol" = ""; shell\open\command = "<path>\RottenAppleLauncher.exe" "%1"

using System;
using System.Diagnostics;
using System.Drawing;
using System.Linq;
using System.Windows.Forms;
using Microsoft.Web.WebView2.WinForms;

static class Program
{
    [STAThread]
    static void Main(string[] args)
    {
        Application.EnableVisualStyles();
        var link = args.FirstOrDefault(a => a.StartsWith("rottenapple://") && a.Length <= 400);
        Application.Run(new ShellForm(link));
    }
}

class ShellForm : Form
{
    readonly WebView2 web = new WebView2 { Dock = DockStyle.Fill };
    Process child;
    readonly string initialLink;

    public ShellForm(string link)
    {
        initialLink = link;
        FormBorderStyle = FormBorderStyle.None;      // the page draws the rail and the drag header
        Size = new Size(1040, 720);
        StartPosition = FormStartPosition.CenterScreen;
        Controls.Add(web);
        Load += async (s, e) => await Start();
        FormClosed += (s, e) => { try { child?.Kill(); } catch { } };
    }

    async System.Threading.Tasks.Task Start()
    {
        await web.EnsureCoreWebView2Async();
        var core = web.CoreWebView2;
        // The only native powers the page gets.
        await core.AddScriptToExecuteOnDocumentCreatedAsync(
            "window.RAShell={close:()=>chrome.webview.postMessage('close'),minimize:()=>chrome.webview.postMessage('minimize'),toggleFullscreen:()=>chrome.webview.postMessage('fullscreen')};");
        core.WebMessageReceived += (s, e) =>
        {
            switch (e.TryGetWebMessageAsString())
            {
                case "close": Close(); break;
                case "minimize": WindowState = FormWindowState.Minimized; break;
                case "fullscreen":
                    if (FormBorderStyle == FormBorderStyle.None && WindowState == FormWindowState.Maximized) WindowState = FormWindowState.Normal;
                    else WindowState = FormWindowState.Maximized;
                    break;
            }
        };
        // Never leave the launcher's own loopback origin.
        core.NavigationStarting += (s, e) => { if (!e.Uri.StartsWith("http://127.0.0.1:")) e.Cancel = true; };
        core.NewWindowRequested += (s, e) => e.Handled = true;

        var psi = new ProcessStartInfo("ra-launcher.exe", "ui --no-open") { RedirectStandardOutput = true, UseShellExecute = false, CreateNoWindow = true };
        child = Process.Start(psi);
        child.OutputDataReceived += (s, e) =>
        {
            if (e.Data != null && e.Data.StartsWith("launcher UI: "))
            {
                var url = e.Data.Substring("launcher UI: ".Length).Split(' ')[0];
                BeginInvoke(new Action(() =>
                {
                    core.Navigate(url);
                    if (initialLink != null)
                        core.NavigationCompleted += async (s2, e2) =>
                            await core.ExecuteScriptAsync("window.RAOpenLink&&window.RAOpenLink(" + System.Text.Json.JsonSerializer.Serialize(initialLink) + ")");
                }));
            }
        };
        child.BeginOutputReadLine();
    }
}
