import type { MountStatus, SavedConnection } from "@/features/dashboard/types";
import type { Provider, StorageFieldName, StorageProviderField, StorageSetupValues } from "./constants";

export function validateStorageField(field: StorageProviderField, value?: string) {
  const text = value?.trim() ?? "";
  if (!text)
    return field.optional || `Enter a value for ${field.label.toLowerCase()}.`;
  if (field.type === "url") {
    try {
      const url = new URL(text);
      if (
        (url.protocol === "https:" ||
          (field.name === "endpoint" && url.protocol === "http:")) &&
        url.hostname &&
        !url.username &&
        !url.password &&
        !text.includes("?") &&
        !text.includes("#")
      )
        return true;
    } catch {
      // Invalid URLs use the same guidance as unsupported URLs.
    }
    if (field.name === "endpoint")
      return "Enter an HTTP or HTTPS endpoint URL without credentials, a query, or a fragment.";
    return "Enter an HTTPS storage account URL without credentials, a query, or a fragment.";
  }
  return true;
}

export function readStorageSettings(provider: Provider, data: StorageSetupValues) {
  const get = (name: StorageFieldName) => data[name]?.trim() ?? "";
  switch (provider) {
    case "s3":
      return {
        provider,
        s3: {
          bucket: get("bucket"),
          endpoint: get("endpoint"),
          region: get("region"),
          accessKeyId: get("accessKeyId"),
          secretAccessKey: get("secretAccessKey"),
          sessionToken: get("sessionToken"),
        },
      };
    case "azure-blob":
      return {
        provider,
        azureBlob: { serviceURL: get("url"), container: get("container") },
      };
    case "sftp":
      return {
        provider,
        privateKeyFile: get("key"),
        sftp: {
          address: get("address"),
          user: get("user"),
          root: get("root"),
          knownHostsFile: get("hosts"),
        },
      };
    case "cloudinary":
      return {
        provider,
        cloudinary: {
          cloudName: get("cloud"),
          apiKey: get("apiKey"),
          apiSecret: get("secret"),
        },
      };
  }
}

export function mountIsActive(status?: MountStatus) {
  return status?.state === "starting" || status?.state === "mounted" || status?.state === "stopping";
}

export function mountLabel(connection: SavedConnection, status?: MountStatus) {
  if (status?.connectionId !== connection.id) return "Mount";
  switch (status.state) {
    case "starting":
      return "Mounting…";
    case "mounted":
      return "Mounted";
    case "stopping":
      return "Unmounting…";
    default:
      return "Mount";
  }
}

