// Rotten Apple in-app SDK for C# (.NET 8, Godot .NET; Unity: copy this file and add System.Text.Json
// or swap the two JSON calls for your serializer). Newline-delimited JSON-RPC 2.0 over the launcher
// socket in RA_LAUNCHER_SOCK; ra.hello with RA_LAUNCH_TOKEN first. C# 9, no other dependencies.
using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.IO;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

namespace RottenApple.Sdk
{
    public static class ErrorCodes
    {
        public const int NotDeclared = -32001, BadToken = -32002, Forbidden = -32003, NotImplemented = -32004,
            Rate = -32005, NotAvailable = -32006, Refused = -32007;
    }

    public sealed class LauncherException : Exception
    {
        public int Code { get; }
        public LauncherException(int code, string message) : base($"launcher error {code}: {message}") { Code = code; }
    }

    public sealed class NotLaunchedException : Exception
    {
        public NotLaunchedException() : base("not started by the Rotten Apple launcher (RA_LAUNCHER_SOCK is not set)") { }
    }

    public sealed class Launcher : IDisposable
    {
        readonly Socket _sock;
        readonly NetworkStream _stream;
        readonly SemaphoreSlim _write = new SemaphoreSlim(1, 1);
        readonly ConcurrentDictionary<string, TaskCompletionSource<JsonElement>> _pending = new();
        int _next;
        public JsonElement Hello { get; private set; }
        public string App => Hello.GetProperty("app").GetString() ?? "";
        /// <summary>Pushed events (method, params JSON). Raised on the reader thread.</summary>
        public event Action<string, string>? Event;

        Launcher(Socket s) { _sock = s; _stream = new NetworkStream(s, true); }

        public static Task<Launcher> ConnectAsync()
        {
            var sock = Environment.GetEnvironmentVariable("RA_LAUNCHER_SOCK");
            var tok = Environment.GetEnvironmentVariable("RA_LAUNCH_TOKEN");
            if (string.IsNullOrEmpty(sock) || string.IsNullOrEmpty(tok)) throw new NotLaunchedException();
            return DialAsync(sock!, tok!);
        }

        public static async Task<Launcher> DialAsync(string path, string token)
        {
            var s = new Socket(AddressFamily.Unix, SocketType.Stream, ProtocolType.Unspecified);
            await s.ConnectAsync(new UnixDomainSocketEndPoint(path)).ConfigureAwait(false);
            var l = new Launcher(s);
            _ = Task.Run(l.ReadLoop);
            try { l.Hello = await l.CallAsync("ra.hello", new { token }).ConfigureAwait(false); }
            catch { l.Dispose(); throw; }
            return l;
        }

        async Task ReadLoop()
        {
            using var r = new StreamReader(_stream, new UTF8Encoding(false), false, 8192, true);
            try
            {
                string? line;
                while ((line = await r.ReadLineAsync().ConfigureAwait(false)) != null)
                {
                    if (line.Length == 0) continue;
                    using var doc = JsonDocument.Parse(line);
                    var m = doc.RootElement;
                    if (!m.TryGetProperty("id", out var id) || id.ValueKind == JsonValueKind.Null)
                    {
                        var method = m.TryGetProperty("method", out var me) ? me.GetString() ?? "" : "";
                        var ps = m.TryGetProperty("params", out var p) ? p.GetRawText() : "null";
                        Event?.Invoke(method, ps);
                        continue;
                    }
                    var key = id.ValueKind == JsonValueKind.String ? id.GetString()! : id.GetRawText();
                    if (!_pending.TryRemove(key, out var tcs)) continue;
                    if (m.TryGetProperty("error", out var err) && err.ValueKind == JsonValueKind.Object)
                        tcs.TrySetException(new LauncherException(err.GetProperty("code").GetInt32(),
                            err.TryGetProperty("message", out var msg) ? msg.GetString() ?? "" : ""));
                    else
                        tcs.TrySetResult(m.TryGetProperty("result", out var res) ? res.Clone() : default);
                }
            }
            catch (Exception) { }
            foreach (var kv in _pending)
                if (_pending.TryRemove(kv.Key, out var t)) t.TrySetException(new IOException("launcher connection closed"));
        }

        public async Task<JsonElement> CallAsync(string method, object? parameters = null, CancellationToken ct = default)
        {
            var id = Interlocked.Increment(ref _next).ToString();
            var tcs = new TaskCompletionSource<JsonElement>(TaskCreationOptions.RunContinuationsAsynchronously);
            _pending[id] = tcs;
            var msg = parameters == null
                ? JsonSerializer.Serialize(new { jsonrpc = "2.0", id, method })
                : JsonSerializer.Serialize(new { jsonrpc = "2.0", id, method, @params = parameters });
            var bytes = Encoding.UTF8.GetBytes(msg + "\n");
            await _write.WaitAsync(ct).ConfigureAwait(false);
            try { await _stream.WriteAsync(bytes, 0, bytes.Length, ct).ConfigureAwait(false); }
            finally { _write.Release(); }
            using (ct.Register(() => { if (_pending.TryRemove(id, out var t)) t.TrySetCanceled(); }))
                return await tcs.Task.ConfigureAwait(false);
        }

        // settings / listing / license / updates
        public async Task<string?> GetSettingAsync(string id) => (await CallAsync("settings.get", new { id })).GetProperty("value").GetString();
        public Task SetSettingAsync(string id, string value) => CallAsync("settings.set", new { id, value });
        public Task<JsonElement> SettingsAsync() => CallAsync("settings.list");
        public Task<JsonElement> ListingAsync() => CallAsync("store.listing");
        public async Task<bool> LicensedAsync() => (await CallAsync("license.check")).GetProperty("licensed").GetBoolean();
        public Task<JsonElement> UpdatesAsync() => CallAsync("updates.status");
        // crash / analytics (off until the person allows them)
        public Task CrashAsync(string exception, string message, string[] stack) => CallAsync("crash.report", new { exception, message, stack });
        public Task BreadcrumbAsync(string text) => CallAsync("crash.breadcrumb", new { text });
        public Task EventAsync(string name, IDictionary<string, object>? props = null) => CallAsync("analytics.event", new { name, props = props ?? new Dictionary<string, object>() });
        // notifications (off by default)
        public async Task<bool> RequestNotificationsAsync() => (await CallAsync("notifications.request")).GetProperty("granted").GetBoolean();
        public Task NotifyAsync(string id, string title, string body, long atMs = 0) => CallAsync("notifications.schedule", new { id, title, body, atMs });
        // data link
        public Task<JsonElement> DataInfoAsync() => CallAsync("data.info");
        public Task<JsonElement> DataGetAsync(string key) => CallAsync("data.get", new { key });
        public Task DataPutAsync(string key, string value) => CallAsync("data.put", new { key, value });
        // Core Pay / Core Players
        public Task<JsonElement> PurchaseAsync(string product) => CallAsync("pay.purchase", new { product });
        public Task<JsonElement> RestoreAsync() => CallAsync("pay.restore");
        public Task<JsonElement> PlayerAsync() => CallAsync("coreplayers.profile");

        public void Dispose() { try { _sock.Shutdown(SocketShutdown.Both); } catch { } _stream.Dispose(); }
    }
}
