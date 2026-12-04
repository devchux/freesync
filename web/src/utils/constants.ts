export const LOCAL_API = "/api/local";
export const DIRECT_API = "/api/direct";
export const DRIVES_API = "/drives";
export const AUTH_API = "/auth";

export const LOCAL_DASHBOARD_ORIGIN = "http://127.0.0.1:8385";
export const DEFAULT_SHARING_PORT = "8484";
export const FREESYNC_SETUP_GUIDE = "https://github.com/devchux/freesync#readme";

export const RECENT_SERVERS_KEY = "freesync.recent-servers";
export const RECENT_SERVERS_LIMIT = 5;
export const MAX_PREVIEW_BYTES = 5 * 1024 * 1024;
export const PREVIEW_CACHE_MS = 2 * 60 * 1000;

export const PASSWORD_MIN_BYTES = 12;
export const PASSWORD_MAX_BYTES = 72;
export const FULL_NAME_MAX_BYTES = 255;

export const QUERY_KEYS = {
  connections: ["dashboard", "direct", "connections"],
  mountStatus: ["dashboard", "direct", "mount"],
  drives: ["dashboard", "managed", "drives"],
  mode: ["dashboard", "mode"],
  hostStatus: ["local", "host"],
  browse: ["local", "browse"],
  filePreview: ["local", "file-preview"],
  members: ["dashboard", "managed", "members"],
  inviteLinks: ["dashboard", "managed", "invite-links"],
} as const;

const STORAGE_PATH = "/connections";

export const ROUTES = {
  storage: STORAGE_PATH,
  addStorage: `${STORAGE_PATH}/new`,
  storageFiles: `${STORAGE_PATH}/:connection/files`,
  settings: "/settings",
  files: "/files",
  trash: "/trash",
  activity: "/activity",
  sharing: "/settings/sharing",
  restoreBackup: "/settings/restore-backup",
  openServer: "/settings/open-server",
  mountDrive: "/settings/mount-drive",
  welcome: "/welcome",
  setup: "/setup",
  server: "/server",
  login: "/login",
  signup: "/signup",
  authorize: "/authorize",
  invite: "/invite",
} as const;

export const SETTINGS_LINKS = [
  { path: ROUTES.sharing, label: "Sharing", description: "Enable sharing and manage backups for your shared drives." },
  { path: ROUTES.restoreBackup, label: "Restore backup", description: "Recover shared drives from a FreeSync backup archive." },
  { path: ROUTES.openServer, label: "Open server", description: "Open a FreeSync server using its address or an invite link." },
  { path: ROUTES.mountDrive, label: "Mount drive", description: "Access a shared drive on this computer." },
];
