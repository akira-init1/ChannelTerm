import { contextBridge, ipcRenderer, webUtils } from "electron";
import { channels, type DesktopAPI } from "../shared/api";
import type { SavedChannelTarget } from "../shared/saved-channels";
import type { TerminalSettings } from "../shared/terminal-settings";
import { isAction } from "../shared/menus";

const api: DesktopAPI = {
  startUBoot: (id, request) =>
    ipcRenderer.invoke(channels.startUBoot, id, request),
  ubootStatus: () => ipcRenderer.invoke(channels.ubootStatus),
  cancelUBoot: (id) => ipcRenderer.invoke(channels.cancelUBoot, id),
  debugSend: (id, payload) =>
    ipcRenderer.invoke(channels.debugSend, id, payload),
  snippets: () => ipcRenderer.invoke(channels.snippets),
  changeSnippet: (change) => ipcRenderer.invoke(channels.changeSnippet, change),
  detectAgents: () => ipcRenderer.invoke(channels.detectAgents),
  changeAgent: (request) => ipcRenderer.invoke(channels.changeAgent, request),
  agentPermissions: (endpoint) =>
    ipcRenderer.invoke(channels.agentPermissions, endpoint),
  agentIdentity: (request) =>
    ipcRenderer.invoke(channels.agentIdentity, request),
  agentHandoff: (request) => ipcRenderer.invoke(channels.agentHandoff, request),
  agentRepair: (request) => ipcRenderer.invoke(channels.agentRepair, request),
  recordings: () => ipcRenderer.invoke(channels.recordings),
  startRecording: (request) =>
    ipcRenderer.invoke(channels.startRecording, request),
  stopRecording: (id) => ipcRenderer.invoke(channels.stopRecording, id),
  deleteRecordingFile: () => ipcRenderer.invoke(channels.deleteRecordingFile),
  hostSettings: () => ipcRenderer.invoke(channels.hostSettings),
  setBackgroundMCP: (enabled) =>
    ipcRenderer.invoke(channels.setBackgroundMCP, enabled),
  saveHostEndpoint: (endpoint) =>
    ipcRenderer.invoke(channels.saveHostEndpoint, endpoint),
  control: (request) => ipcRenderer.invoke(channels.control, request),
  selectDroppedFiles: async (id, files) => {
    try {
      if (!Array.isArray(files) || files.length < 1 || files.length > 16)
        throw new Error();
      const paths = files.map((file) => webUtils.getPathForFile(file));
      if (paths.some((path) => !path)) throw new Error();
      return await ipcRenderer.invoke(channels.selectDroppedFiles, id, paths);
    } catch {
      return {
        ok: false,
        error: {
          code: "invalid_input",
          message: "Drop up to 16 files or folders from the file manager.",
        },
      };
    }
  },
  transferPreference: () => ipcRenderer.invoke(channels.transferPreference),
  saveTransferPreference: (mode) =>
    ipcRenderer.invoke(channels.saveTransferPreference, mode),
  connectionPolicies: (change) =>
    ipcRenderer.invoke(channels.connectionPolicies, change),
  publishTabs: (rows) => ipcRenderer.invoke(channels.publishTabs, rows),
  openedTabs: () => ipcRenderer.invoke(channels.openedTabs),
  focusTab: (id) => ipcRenderer.invoke(channels.focusTab, id),
  peers: () => ipcRenderer.invoke(channels.peers),
  attachPeer: (peer, id) => ipcRenderer.invoke(channels.attachPeer, peer, id),
  windowInfo: () => ipcRenderer.invoke(channels.windowInfo),
  openProjectHomepage: () => ipcRenderer.invoke(channels.openProjectHomepage),
  openProjectDocumentation: () =>
    ipcRenderer.invoke(channels.openProjectDocumentation),
  newWindow: () => ipcRenderer.invoke(channels.newWindow),
  closeWindow: () => ipcRenderer.invoke(channels.closeWindow),
  focusWindow: (direction) =>
    ipcRenderer.invoke(channels.focusWindow, direction),
  moveTab: (id, inputPaused, alias) =>
    ipcRenderer.invoke(channels.moveTab, id, inputPaused, alias),
  acceptMovedTab: (moveId, id) =>
    ipcRenderer.invoke(channels.acceptMovedTab, moveId, id),
  onWindowCount: (listener) => {
    const receive = (_event: Electron.IpcRendererEvent, count: unknown) => {
      if (
        typeof count === "number" &&
        Number.isInteger(count) &&
        count >= 1 &&
        count <= 16
      )
        listener(count);
    };
    ipcRenderer.on(channels.windowCount, receive);
    return () => ipcRenderer.removeListener(channels.windowCount, receive);
  },
  readClipboard: (id) => ipcRenderer.invoke(channels.readClipboard, id),
  writeClipboard: (id, text) =>
    ipcRenderer.invoke(channels.writeClipboard, id, text),
  copyAITarget: (id, locale) =>
    ipcRenderer.invoke(channels.copyAITarget, id, locale),
  chooseTransferPath: (sessionId, direction, kind) =>
    ipcRenderer.invoke(channels.chooseTransferPath, sessionId, direction, kind),
  browseDirectory: (sessionId, path) =>
    ipcRenderer.invoke(channels.browseDirectory, sessionId, path),
  startTransfer: (request) =>
    ipcRenderer.invoke(channels.startTransfer, request),
  startSSHTransfer: (request) =>
    ipcRenderer.invoke(channels.startSSHTransfer, request),
  sshTransfers: () => ipcRenderer.invoke(channels.sshTransfers),
  interruptSSHTransfer: (id) =>
    ipcRenderer.invoke(channels.interruptSSHTransfer, id),
  managedTransfers: () => ipcRenderer.invoke(channels.managedTransfers),
  cancelSSHTransfer: (id) => ipcRenderer.invoke(channels.cancelSSHTransfer, id),
  transferCheckpoints: (sessionId) =>
    ipcRenderer.invoke(channels.transferCheckpoints, sessionId),
  resumeTransfer: (sessionId, checkpointId) =>
    ipcRenderer.invoke(channels.resumeTransfer, sessionId, checkpointId),
  transfers: (sessionId) => ipcRenderer.invoke(channels.transfers, sessionId),
  cancelTransfer: (sessionId, transferId) =>
    ipcRenderer.invoke(channels.cancelTransfer, sessionId, transferId),
  resolveTransferCancel: (confirmationId, confirm) =>
    ipcRenderer.invoke(channels.resolveTransferCancel, confirmationId, confirm),
  info: () => ipcRenderer.invoke(channels.info),
  connect: () => ipcRenderer.invoke(channels.connect),
  disconnect: () => ipcRenderer.invoke(channels.disconnect),
  list: () => ipcRenderer.invoke(channels.list),
  savedChannels: () => ipcRenderer.invoke(channels.savedChannels),
  connectSavedChannel: (request) =>
    ipcRenderer.invoke(channels.connectSavedChannel, request),
  bindSavedChannel: (request) =>
    ipcRenderer.invoke(channels.bindSavedChannel, request),
  channelGrants: (request) =>
    ipcRenderer.invoke(channels.channelGrants, request),
  debugOverview: () => ipcRenderer.invoke(channels.debugOverview),
  serialProfiles: () => ipcRenderer.invoke(channels.serialProfiles),
  changeSerialProfile: (request) =>
    ipcRenderer.invoke(channels.changeSerialProfile, request),
  serialPorts: () => ipcRenderer.invoke(channels.serialPorts),
  devices: () => ipcRenderer.invoke(channels.devices),
  deviceDecision: (selection) =>
    ipcRenderer.invoke(channels.deviceDecision, selection),
  sshTrustPrompt: () => ipcRenderer.invoke(channels.sshTrustPrompt),
  resolveSSHTrust: (id, accept) =>
    ipcRenderer.invoke(channels.resolveSSHTrust, id, accept),
  openConnection: (request) =>
    ipcRenderer.invoke(channels.openConnection, request),
  resize: (id, size) => ipcRenderer.invoke(channels.resize, id, size),
  resizeControl: (id, action) =>
    ipcRenderer.invoke(channels.resizeControl, id, action),
  attach: (
    id: string | SavedChannelTarget,
    settings?: TerminalSettings,
    sourceAttachmentId?: string,
  ) => ipcRenderer.invoke(channels.attach, id, settings, sourceAttachmentId),
  detach: (id) => ipcRenderer.invoke(channels.detach, id),
  previewRelease: (id) => ipcRenderer.invoke(channels.previewRelease, id),
  discardRelease: (ticket) =>
    ipcRenderer.invoke(channels.discardRelease, ticket),
  confirmRelease: (ticket) =>
    ipcRenderer.invoke(channels.confirmRelease, ticket),
  closeSession: (id) => ipcRenderer.invoke(channels.closeSession, id),
  activity: (id) => ipcRenderer.invoke(channels.activity, id),
  agentActivity: (request) =>
    ipcRenderer.invoke(channels.agentActivity, request),
  cancelAgentActivity: (id) =>
    ipcRenderer.invoke(channels.cancelAgentActivity, id),
  saveDiagnostics: (request) =>
    ipcRenderer.invoke(channels.saveDiagnostics, request),
  cancelDiagnostics: () => ipcRenderer.invoke(channels.cancelDiagnostics),
  browseSSH: (request) => ipcRenderer.invoke(channels.browseSSH, request),
  manageSSH: (request) => ipcRenderer.invoke(channels.manageSSH, request),
  cancelSSHBrowse: () => ipcRenderer.invoke(channels.cancelSSHBrowse),
  read: (id) => ipcRenderer.invoke(channels.read, id),
  write: (id, data) => ipcRenderer.invoke(channels.write, id, data),
  syncMenu: (state) => ipcRenderer.invoke(channels.menuState, state),
  onMenuAction: (listener) => {
    // Never pass the Electron event or an arbitrary IPC subscription to React.
    const receive = (_event: Electron.IpcRendererEvent, action: unknown) => {
      if (isAction(action)) listener(action);
    };
    ipcRenderer.on(channels.menuAction, receive);
    return () => ipcRenderer.removeListener(channels.menuAction, receive);
  },
  quit: () => ipcRenderer.invoke(channels.quit),
  onFileCloseBlocked: (listener) => {
    // A fixed notification only; neither Electron events nor payloads cross the bridge.
    const receive = (_event: Electron.IpcRendererEvent, ...args: unknown[]) => {
      if (args.length === 0) listener();
    };
    ipcRenderer.on(channels.fileCloseBlocked, receive);
    return () => ipcRenderer.removeListener(channels.fileCloseBlocked, receive);
  },
};
contextBridge.exposeInMainWorld("channelterm", Object.freeze(api));
