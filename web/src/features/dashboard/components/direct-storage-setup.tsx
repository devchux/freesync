import { useEffect, useRef, useState } from "react"
import { useForm, useWatch, type SubmitHandler } from "react-hook-form"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select"
import { toast } from "@/components/ui/toast"
import type { Provider } from "../api/direct-storage"
import { useMountStatus, useMountStorage, useTestConnection } from "../hooks/use-direct-storage"

type FieldName = "bucket" | "url" | "container" | "address" | "user" | "root" | "key" | "passphrase" | "hosts" | "cloud" | "apiKey" | "secret"
type SetupValues = { provider: Provider | "" } & Partial<Record<FieldName, string>>
type ProviderField = { name: FieldName; label: string; type?: string; optional?: boolean; placeholder?: string }

const providers: Record<Provider, { label: string; hint: string; fields: ProviderField[] }> = {
  s3: {
    label: "Amazon S3",
    hint: "Uses the AWS credentials and region available to FreeSync on this computer.",
    fields: [{ name: "bucket", label: "Bucket name" }],
  },
  "azure-blob": {
    label: "Azure Blob Storage",
    hint: "Uses the Azure credentials available to FreeSync on this computer.",
    fields: [{ name: "url", label: "Storage account URL", type: "url" }, { name: "container", label: "Container name" }],
  },
  sftp: {
    label: "SFTP",
    hint: "Use a local SSH private key and a known hosts file.",
    fields: [
      { name: "address", label: "Server address (host:port)" },
      { name: "user", label: "SSH username" },
      { name: "root", label: "Remote directory" },
      { name: "key", label: "Private key file path" },
      { name: "passphrase", label: "Private key passphrase", type: "password", optional: true },
      { name: "hosts", label: "Known hosts file path", placeholder: "~/.ssh/known_hosts", optional: true },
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
}

function validateField(field: ProviderField, value?: string) {
  const text = value?.trim() ?? ""
  if (!text) return field.optional || `Enter a value for ${field.label.toLowerCase()}.`
  if (field.type === "url") {
    try {
      const url = new URL(text)
      if (url.protocol === "https:" && url.hostname && !url.username && !url.password && !url.search && !url.hash) return true
    } catch {
      // Invalid URLs use the same guidance as unsupported URLs.
    }
    return "Enter an HTTPS storage account URL without credentials, a query, or a fragment."
  }
  return true
}

function readSettings(provider: Provider, data: SetupValues) {
  const get = (name: FieldName) => data[name]?.trim() ?? ""
  switch (provider) {
    case "s3": return { provider, s3: { bucket: get("bucket") } }
    case "azure-blob": return { provider, azureBlob: { serviceURL: get("url"), container: get("container") } }
    case "sftp": return {
      provider, privateKeyFile: get("key"),
      sftp: { address: get("address"), user: get("user"), root: get("root"), knownHostsFile: get("hosts") },
    }
    case "cloudinary": return { provider, cloudinary: { cloudName: get("cloud"), apiKey: get("apiKey"), apiSecret: get("secret") } }
  }
}

export function DirectStorageSetup() {
  const { control, register, handleSubmit, formState: { errors, isSubmitting } } = useForm<SetupValues>({
    defaultValues: { provider: "" },
    shouldUnregister: true,
  })
  const provider = useWatch({ control, name: "provider" })
  const [tested, setTested] = useState<{ writable: boolean }>()
  const [writable, setWritable] = useState(false)
  const [error, setError] = useState("")
  const { data: status, isError: statusError } = useMountStatus()
  const test = useTestConnection()
  const mount = useMountStorage()
  const mounted = status?.state === "mounted"
  const starting = status?.state === "starting"
  const mountState = status?.state
  const previousMountState = useRef<typeof mountState>(undefined)

  useEffect(() => {
    const previous = previousMountState.current
    previousMountState.current = mountState
    if (previous === mountState) return

    if (mountState === "mounted" && previous) {
      toast.add({ title: "Drive mounted" })
    }
    if (mountState === "error") {
      toast.add({
        title: "Couldn’t mount the drive",
        description: "Check the filesystem runtime and mount location. See the FreeSync terminal for details.",
      })
    }
  }, [mountState])

  useEffect(() => {
    if (statusError) {
      toast.add({ title: "Couldn’t check mount status", description: "FreeSync will retry automatically." })
    }
  }, [statusError])

  function resetTest() {
    setTested(undefined)
    setWritable(false)
    setError("")
  }

  const submit: SubmitHandler<SetupValues> = async (data, event) => {
    if (!data.provider || test.isPending || mount.isPending || mounted || starting) return
    const action = (event?.nativeEvent as SubmitEvent | undefined)?.submitter?.getAttribute("value") === "mount" ? "mount" : "test"
    if (action === "mount" && !tested) return
    const settings = readSettings(data.provider, data)
    const passphrase = data.passphrase ?? ""
    setError("")
    try {
      if (action === "test") {
        setTested(undefined)
        setWritable(false)
        setTested(await test.mutateAsync({ settings, passphrase }))
        toast.add({ title: "Connection verified" })
      } else {
        await mount.mutateAsync({ settings, passphrase, writable })
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Try again.")
    } finally {
      if (action === "test") test.reset()
      else mount.reset()
    }
  }

  const selected = provider ? providers[provider] : undefined
  const locked = isSubmitting || starting || mounted
  return (
    <div className="flex flex-col gap-4">
      {mounted && (
        <Alert role="status">
          <AlertTitle>Drive mounted</AlertTitle>
          <AlertDescription>
            <p>Open <code className="break-all">{status.location}</code> in your file manager.</p>
            <p>{status.writable ? "Read and write" : "Read only"}</p>
          </AlertDescription>
        </Alert>
      )}
      {status?.supported === false && (
        <Alert>
          <AlertTitle>Mounting requires a mount-enabled build</AlertTitle>
          <AlertDescription>You can test your connection here. Build FreeSync with macFUSE, FUSE 3, or WinFsp to mount on this computer.</AlertDescription>
        </Alert>
      )}

      <form noValidate onSubmit={handleSubmit(submit)}>
        <fieldset disabled={locked} className="flex min-w-0 flex-col gap-4">
          <FieldGroup className="gap-4">
            <Field data-invalid={Boolean(errors.provider)}>
              <FieldLabel htmlFor="direct-provider">Provider</FieldLabel>
              <NativeSelect
                id="direct-provider"
                className="w-full"
                required
                aria-invalid={Boolean(errors.provider)}
                aria-describedby={errors.provider ? "direct-provider-error" : undefined}
                {...register("provider", { required: "Choose a storage provider.", onChange: resetTest })}
              >
                <NativeSelectOption value="" disabled>Choose a provider</NativeSelectOption>
                {Object.entries(providers).map(([value, item]) => <NativeSelectOption key={value} value={value}>{item.label}</NativeSelectOption>)}
              </NativeSelect>
              {selected && <FieldDescription>{selected.hint}</FieldDescription>}
              {errors.provider && <FieldError id="direct-provider-error">{errors.provider.message}</FieldError>}
            </Field>
            {selected?.fields.map((field) => {
              const error = errors[field.name]
              const id = `direct-${field.name}`
              return (
                <Field key={`${provider}-${field.name}`} data-invalid={Boolean(error)}>
                  <FieldLabel htmlFor={id}>{field.label}</FieldLabel>
                  <Input
                    id={id}
                    type={field.type ?? "text"}
                    placeholder={field.placeholder}
                    required={!field.optional}
                    aria-invalid={Boolean(error)}
                    aria-describedby={error ? `${id}-error` : undefined}
                    {...register(field.name, { validate: (value) => validateField(field, value), onChange: resetTest })}
                  />
                  {error && <FieldError id={`${id}-error`}>{error.message}</FieldError>}
                </Field>
              )
            })}
          </FieldGroup>

          {tested && <p role="status" className="text-sm">Connection verified. {tested.writable ? "Read-only by default." : "This provider mounts read-only."}</p>}
          {tested?.writable && (
            <Field orientation="horizontal">
              <Checkbox id="direct-writable" checked={writable} onCheckedChange={setWritable} />
              <div>
                <FieldLabel htmlFor="direct-writable">Enable write access</FieldLabel>
                <FieldDescription>Requires provider permissions to read, write, and delete objects.</FieldDescription>
              </div>
            </Field>
          )}
          {error && (
            <Alert variant="destructive">
              <AlertTitle>Setup couldn’t continue</AlertTitle>
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" value="test" variant="outline" disabled={locked}>
              {test.isPending ? "Testing…" : "Test connection"}
            </Button>
            <Button type="submit" value="mount" disabled={!tested || !status?.supported || statusError || locked}>
              {mount.isPending || starting ? "Mounting…" : "Mount drive"}
            </Button>
          </div>
        </fieldset>
      </form>
    </div>
  )
}
