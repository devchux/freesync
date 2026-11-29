import { useState } from "react";
import { useForm, useWatch, type SubmitHandler } from "react-hook-form";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/select";
import { toast } from "@/components/ui/toast";
import type { Provider } from "../api/storage";
import { useSaveConnection } from "../hooks/storage";

type FieldName =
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
type SetupValues = { provider: Provider | ""; name: string } & Partial<
  Record<FieldName, string>
>;
type ProviderField = {
  name: FieldName;
  label: string;
  type?: string;
  optional?: boolean;
  placeholder?: string;
};

export const providers: Record<
  Provider,
  { label: string; hint: string; fields: ProviderField[] }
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

function validateField(field: ProviderField, value?: string) {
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

function readSettings(provider: Provider, data: SetupValues) {
  const get = (name: FieldName) => data[name]?.trim() ?? "";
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

export function DirectStorageSetup({
  onSaved,
  hasCancel,
  onCancel,
}: {
  onSaved: () => void;
  onCancel?: () => void;
  hasCancel?: boolean;
}) {
  const {
    control,
    register,
    handleSubmit,
    formState: { errors, isSubmitting },
  } = useForm<SetupValues>({
    defaultValues: { provider: "", name: "" },
    shouldUnregister: true,
  });
  const provider = useWatch({ control, name: "provider" });
  const [error, setError] = useState("");
  const save = useSaveConnection();

  const submit: SubmitHandler<SetupValues> = async (data) => {
    if (!data.provider) return;
    setError("");
    try {
      await save.mutateAsync({
        name: data.name.trim(),
        settings: readSettings(data.provider, data),
        passphrase: data.passphrase ?? "",
      });
      toast.add({ title: "Storage connection saved" });
      onSaved();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Try again.");
    } finally {
      save.reset();
    }
  };

  const selected = provider ? providers[provider] : undefined;
  return (
    <form noValidate onSubmit={handleSubmit(submit)}>
      <fieldset disabled={isSubmitting} className="flex min-w-0 flex-col gap-4">
        <FieldGroup className="gap-4">
          <Field data-invalid={Boolean(errors.name)}>
            <FieldLabel htmlFor="direct-name">Connection name</FieldLabel>
            <Input
              id="direct-name"
              placeholder="e.g. Work files"
              required
              maxLength={80}
              aria-invalid={Boolean(errors.name)}
              aria-describedby={errors.name ? "direct-name-error" : undefined}
              {...register("name", {
                validate: (value) =>
                  Boolean(value.trim()) || "Enter a connection name.",
              })}
            />
            {errors.name && (
              <FieldError id="direct-name-error">
                {errors.name.message}
              </FieldError>
            )}
          </Field>
          <Field data-invalid={Boolean(errors.provider)}>
            <FieldLabel htmlFor="direct-provider">Provider</FieldLabel>
            <NativeSelect
              id="direct-provider"
              className="w-full"
              required
              aria-invalid={Boolean(errors.provider)}
              aria-describedby={
                errors.provider ? "direct-provider-error" : undefined
              }
              {...register("provider", {
                required: "Choose a storage provider.",
              })}
            >
              <NativeSelectOption value="" disabled>
                Choose a provider
              </NativeSelectOption>
              {Object.entries(providers).map(([value, item]) => (
                <NativeSelectOption key={value} value={value}>
                  {item.label}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            {selected && <FieldDescription>{selected.hint}</FieldDescription>}
            {errors.provider && (
              <FieldError id="direct-provider-error">
                {errors.provider.message}
              </FieldError>
            )}
          </Field>
          {selected?.fields.map((field) => {
            const error = errors[field.name];
            const id = `direct-${field.name}`;
            return (
              <Field
                key={`${provider}-${field.name}`}
                data-invalid={Boolean(error)}
              >
                <FieldLabel htmlFor={id}>{field.label}</FieldLabel>
                <Input
                  id={id}
                  type={field.type ?? "text"}
                  placeholder={field.placeholder}
                  required={!field.optional}
                  aria-invalid={Boolean(error)}
                  aria-describedby={error ? `${id}-error` : undefined}
                  {...register(field.name, {
                    validate: (value) => validateField(field, value),
                  })}
                />
                {error && (
                  <FieldError id={`${id}-error`}>{error.message}</FieldError>
                )}
              </Field>
            );
          })}
        </FieldGroup>

        {error && (
          <Alert variant="destructive">
            <AlertTitle>Setup couldn’t continue</AlertTitle>
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <div className="flex gap-2">
          {hasCancel && (
            <Button variant="ghost" onClick={onCancel}>
              Cancel
            </Button>
          )}
          <Button type="submit" className="self-start">
            {isSubmitting ? "Saving…" : "Save"}
          </Button>
        </div>
      </fieldset>
    </form>
  );
}
