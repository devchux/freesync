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

export type Provider = "s3" | "azure-blob" | "sftp" | "cloudinary";

export type StorageFieldName =
  | "bucket"
  | "endpoint"
  | "region"
  | "accessKeyId"
  | "secretAccessKey"
  | "sessionToken"
  | "url"
  | "container"
  | "address"
  | "user"
  | "root"
  | "key"
  | "passphrase"
  | "hosts"
  | "cloud"
  | "apiKey"
  | "secret";
export type StorageSetupValues = { provider: Provider | ""; name: string } & Partial<
  Record<StorageFieldName, string>
>;
export type StorageProviderField = {
  name: StorageFieldName;
  label: string;
  type?: string;
  optional?: boolean;
  placeholder?: string;
};

export const STORAGE_PROVIDERS: Record<
  Provider,
  { label: string; hint: string; fields: StorageProviderField[] }
> = {
  s3: {
    label: "S3-compatible storage",
    hint: "Use the access keys issued by your storage provider. FreeSync saves them in your system credential store.",
    fields: [
      { name: "bucket", label: "Bucket name" },
      { name: "endpoint", label: "Endpoint URL", type: "url", optional: true },
      {
        name: "region",
        label: "Signing region",
        placeholder: "auto for Cloudflare R2",
      },
      { name: "accessKeyId", label: "Access key ID" },
      { name: "secretAccessKey", label: "Secret access key", type: "password" },
      {
        name: "sessionToken",
        label: "Session token (temporary credentials only)",
        type: "password",
        optional: true,
        placeholder: "Leave blank for standard access keys",
      },
    ],
  },
  "azure-blob": {
    label: "Azure Blob Storage",
    hint: "Uses the Azure credentials available to FreeSync on this computer.",
    fields: [
      { name: "url", label: "Storage account URL", type: "url" },
      { name: "container", label: "Container name" },
    ],
  },
  sftp: {
    label: "SFTP",
    hint: "Use a local SSH private key and a known hosts file. If your key has a passphrase, you’ll enter it again when mounting.",
    fields: [
      { name: "address", label: "Server address (host:port)" },
      { name: "user", label: "SSH username" },
      { name: "root", label: "Remote directory" },
      { name: "key", label: "Private key file path" },
      {
        name: "passphrase",
        label: "Private key passphrase",
        type: "password",
        optional: true,
      },
      {
        name: "hosts",
        label: "Known hosts file path",
        placeholder: "~/.ssh/known_hosts",
        optional: true,
      },
    ],
  },
  cloudinary: {
    label: "Cloudinary",
    hint: "Use the API credentials for your Cloudinary product environment.",
    fields: [
      { name: "cloud", label: "Cloud name" },
      { name: "apiKey", label: "API key" },
      { name: "secret", label: "API secret", type: "password" },
    ],
  },
};
