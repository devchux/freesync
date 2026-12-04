import { Save } from "lucide-react";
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
import { STORAGE_PROVIDERS, type StorageSetupValues } from "@/features/dashboard/lib/storage-providers";
import { readStorageSettings, validateStorageField } from "@/features/dashboard/lib/storage";
import { useSaveConnection } from "../hooks/storage";

export function DirectStorageSetup({ onSaved }: { onSaved: () => void }) {
  const {
    control,
    register,
    handleSubmit,
    formState: { errors, isSubmitting },
  } = useForm<StorageSetupValues>({
    defaultValues: { provider: "", name: "" },
    shouldUnregister: true,
  });
  const provider = useWatch({ control, name: "provider" });
  const [error, setError] = useState("");
  const save = useSaveConnection();

  const submit: SubmitHandler<StorageSetupValues> = async (data) => {
    if (!data.provider) return;
    setError("");
    try {
      await save.mutateAsync({
        name: data.name.trim(),
        settings: readStorageSettings(data.provider, data),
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

  const selected = provider ? STORAGE_PROVIDERS[provider] : undefined;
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
              {Object.entries(STORAGE_PROVIDERS).map(([value, item]) => (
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
                    validate: (value) => validateStorageField(field, value),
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
        <Button type="submit" className="self-start">
          <Save aria-hidden="true" data-icon="inline-start" />
          {isSubmitting ? "Checking and saving…" : "Save connection"}
        </Button>
      </fieldset>
    </form>
  );
}
