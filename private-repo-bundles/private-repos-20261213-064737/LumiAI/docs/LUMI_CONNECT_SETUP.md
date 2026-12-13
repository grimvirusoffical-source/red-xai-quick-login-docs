# Lumi Connect

Mac setup guide • Private review build • October 18, 2026

## What you are getting

Lumi Connect adds a red X card in LumiAI's Settings and an optional backup route in main Chat. Lumi can answer with her local model, or use an eligible ChatGPT model when you choose backup. Her existing training controls keep their own behavior.

The app code is on the Lumi Connect pull-request branch. A companion ChatGPT plugin can explain the setup, but adding that plugin does not install the app update or connect an account. This guide supersedes the earlier Windows guide.

## 1. Open the updated app on your Mac

This is a source review build, not a signed Mac installer. You need access to your private GitHub repo, Git, Node.js with npm, internet access, and free space for the app's AI runtime. The first launch downloads Python 3.11 and its dependencies; it can take several minutes and multiple gigabytes.

**Before starting:** quit your installed LumiAI app and back up `~/LumiAI/data`. The development launch normally uses that same data folder, so do not run both versions at once. These commands create a separate source folder and do not replace `/Applications/LumiAI.app`.

If `npm` is missing, install the LTS release from the official Node.js download page linked at the end, then reopen Terminal. If Git is missing, use Apple's developer tools or GitHub Desktop to clone the branch.

Open Terminal in a folder where you keep projects and run:

```bash
git clone --branch cursor/lumi-connect-chatgpt-f55b \
  https://github.com/grimvirusoffical-source/LumiAI.git \
  LumiAI-Connect
cd LumiAI-Connect
bash scripts/fetch_uv_mac.sh
cd desktop
npm ci
npm start
```

Use your normal GitHub sign-in if Git asks. If `LumiAI-Connect` already exists, use another new folder name; do not overwrite an existing working copy. The uv helper comes from Astral's official release. Electron then performs the app's existing Mac-aware runtime setup and opens LumiAI.

For a completely separate first test, replace the last command with `LUMIAI_ROOT="$HOME/LumiAI-Connect-Test" npm start`. That creates a fresh profile without your existing models, history, or persona. A local model must be set up there separately before local replies can work.

---

## 2. Connect your ChatGPT account

1. In the native LumiAI window, open **Settings** and find the red X **Lumi Connect** card. Agents > AI Providers also links to Settings, but the API-key provider card is a separate feature.
2. Click **Continue with ChatGPT**. Finish sign-in and authorization yourself in the official OpenAI browser page. Keep Lumi open while the browser returns to its temporary local callback. Use **Cancel sign-in** if needed.
3. Read the first-use plan explanation and click **Got it**. A connected account is only the sign-in check; no model reply has been tested yet.
4. Click **Load models**, then select a **ChatGPT plan model** from the returned list. The list is account-specific, so there is no hardcoded model name to type.
5. To allow backup, check **Allow cloud model requests (current message and system prompt)** and **Allow Lumi Connect to use my ChatGPT plan or credits for eligible requests**.
6. Leave both extra history and retrieved-memory boxes unchecked for the smallest amount of sharing. Choose a route, then click **Save Lumi Connect settings**.

Never paste an API key, password, access token, or callback URL into a chat. The sign-in flow belongs in the app and the official browser page. Access, refresh, and ID tokens are stored in the macOS Keychain. Lumi writes only non-secret account labels to `lumi-connect/accounts.json`. If authorization is declined or unavailable for your account, keep using local mode.

## 3. Choose when backup is used

- **Local only:** no ChatGPT request from this route. This is the default.
- **Prefer local, use backup if unavailable:** try the configured local model first. Only supported local availability failures may trigger backup; this is not a detector of whether an answer is smart enough.
- **Use backup now:** send eligible main Chat requests to the selected ChatGPT model, after the two consent checks are enabled.

In **main Chat**, check **Use Lumi Connect route** before sending. Without this checkbox, the existing chat route keeps its behavior. Changing the route in Settings is not enough by itself. The answer shows its provider/model, with **Using ChatGPT plan** when applicable and a **Manage usage** link.

For the first live check, choose **Use backup now**, send a harmless short message, and wait for a complete answer. This uses your authorized plan or credits. Then choose your preferred everyday route. A successful sign-in without a completed answer does not prove inference works.

---

## 4. What leaves your computer

For a ChatGPT backup request, Lumi sends the current message and her configured system/persona prompt to OpenAI. That prompt can contain information you have put into Lumi's persona. Review it before enabling cloud requests.

Extra context has separate switches:

- **Also share recent Lumi chat history with ChatGPT:** includes up to eight recent user/assistant records from the local main Chat database, which may include earlier conversations.
- **Also share retrieved Lumi memory with ChatGPT:** includes relevant text found in Lumi's local retrieval library. This is its own backup-context switch.

Both are off by default. Leaving history off means the backup may not know what you said in earlier turns. Leaving memory off means it will not know Lumi's retrieved local notes. Enabling these options is a deliberate data-sharing choice; avoid including information you do not want sent to OpenAI.

**This is inference, not training.** Backup replies may be retained as ordinary main Chat history, but the Lumi Connect path does not automatically feed them into Lumi's training or long-term-learning stores. The AI Providers "Use outputs for training" checkbox does not apply here, and it cannot turn training on for these replies. The app's existing VTuber, agents, calls, Lumi Private, and autonomous features are outside this backup route. Lumi Private transcripts are not read, even when history or memory sharing is on.

The connection does not import your ChatGPT conversations, this assistant's memory, or a private assistant identity. Lumi remains your app with her own persona and the context you choose to provide.

## 5. Plan usage and limits

OpenAI documents this Sign in with ChatGPT route for open-source and locally hosted apps. Lumi Connect uses it in the local desktop app; account, workspace, model, and usage restrictions still apply. Personal use is not a promise of account eligibility or unlimited usage.

Click **Manage usage** to open ChatGPT's official usage settings. If a limit or authorization error occurs, the app reports it. Lumi Connect does not silently switch to separately billed API usage. The existing AI Providers feature remains separate and can have its own billing and training settings.

This release handles text chat. It does not add voice calls, image generation, tools, website hosting, or a universal connection to other apps. Recheck OpenAI's supported integration route before turning Lumi into a hosted or paid service.

---

## 6. Common setup problems

**The Lumi Connect card is missing.** Confirm you launched this branch's source, not the older app in Applications. Quit duplicate Lumi processes before relaunching.

**Controls are disabled in a browser or on your phone.** Account and backup controls require the native LumiAI desktop app. Do not expose the sign-in callback or token storage through the LAN API.

**Sign-in times out or is cancelled.** Keep Lumi open, complete the official browser flow, and try again. Do not copy callback URLs into tools or messages. A new attempt creates fresh login state.

**Secret storage is unavailable.** The connection requires the OS-protected credential store. On Mac, make sure your normal login Keychain is available and respond to its access prompt yourself. Do not replace this with a plaintext token file.

**No eligible models appear.** Select the intended account and click Load models. If the service still returns none, check account/workspace restrictions or retry later. Do not guess a hidden model slug.

**Backup does not run.** Check the main Chat route checkbox, saved route, selected account/model, and both cloud/plan consent boxes. Account changes and disconnection reset route/plan approval so you can review them again.

**Local replies fail.** Ensure the local GGUF model is installed and selected in the existing app. A fresh isolated profile has no models. Use backup now only if you want and authorize cloud use; do not delete your model or training data to test fallback.

**Dependency installation fails.** Read the bootstrap error. Verify internet access and free disk space. If llama.cpp needs a source build on Mac, Apple's Command Line Tools may be required. Do not bypass OS security warnings or install arbitrary replacement binaries.

## 7. Disconnect or go back

Choose **Local only** and save to stop this route using your plan. **Disconnect** removes the local renewable session and attempts revocation; if it reports a network/revocation warning, review the connection in ChatGPT settings too. Keep secrets out of screenshots and support logs.

To return to your installed app, quit the development app and open your original LumiAI. Your installed application bundle was not replaced. Do not delete `~/LumiAI/data` or run Git reset/clean commands against an unrelated working copy.

---

## 8. Verification and release status

This is a private draft review build. Source-level and offline test results are listed in the pull request. Real Mac packaging/Keychain behavior, your ChatGPT authorization, account eligibility, and a live model reply still need an authorized test on your Mac. No account grant or paid request was made while preparing this build.

The source archive excludes user chats, credentials, model weights, virtual environments, and installed dependencies. It includes the integration, red X assets, tests, and this guide. Downloading it is not installation. The companion plugin is a setup assistant and can be used without granting it access to Lumi's local files or accounts.

## Links and official references

- This branch's pull request: https://github.com/grimvirusoffical-source/LumiAI/pull/2
- Optional ChatGPT setup helper (not part of this repo, and not required): https://chatgpt.com/plugins/plugins_6ad4109bc104819192a50677f07e5763
- OpenAI plan usage and local-app scope: https://developers.openai.com/siwc/token-sharing-open-source
- OpenAI registration and sign-in: https://developers.openai.com/siwc/token-sharing-open-source/sign-in
- OpenAI accounts and sessions: https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions
- OpenAI models and inference: https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference
- OpenAI preview limitations: https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations
- OpenAI plan-use interface guidelines: https://developers.openai.com/siwc/ui-ux-guidelines
- Manage ChatGPT usage: https://chatgpt.com/settings/usage
- Node.js official download: https://nodejs.org/en/download
- GitHub cloning instructions: https://docs.github.com/en/repositories/creating-and-managing-repositories/cloning-a-repository
- Apple developer tools: https://developer.apple.com/xcode/resources/

The guide describes this reviewed Lumi Connect implementation. When the app or OpenAI preview changes, inspect the current version before reusing these steps.
