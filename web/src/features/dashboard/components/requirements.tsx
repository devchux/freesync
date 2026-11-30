import { FREESYNC_SETUP_GUIDE } from "@/utils/constants";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";

export function MountRequirements({ platform }: { platform?: string }) {
  return (
    <Alert role="status" className="p-4">
      <AlertTitle>
        {platform === "darwin" ? "To open this drive in Finder" :
          platform === "windows" ? "To open this drive in File Explorer" :
          "To open this drive in your file manager"}
      </AlertTitle>
      <AlertDescription>
        {platform === "darwin" && (
          <ol className="mt-2 list-decimal space-y-2 ps-5">
            <li><a className="underline" href="https://macfuse.io/" target="_blank" rel="noreferrer">Download and install macFUSE</a>.</li>
            <li>From the FreeSync source folder, run <code>make build-macos</code> to build FreeSync with Finder support.</li>
            <li>Stop the current dashboard, run <code>./bin/freesync-macos ui</code>, then try mounting again.</li>
          </ol>
        )}
        {platform === "windows" && (
          <ol className="mt-2 list-decimal space-y-2 ps-5">
            <li><a className="underline" href="https://winfsp.dev/rel/" target="_blank" rel="noreferrer">Download and install WinFsp</a>.</li>
            <li>Build FreeSync with Windows mounting support using <code>make build-windows</code> from the source folder on macOS or Linux.</li>
            <li>Copy the resulting executable to this computer, start it with the <code>ui</code> command, then try mounting again.</li>
          </ol>
        )}
        {platform === "linux" && (
          <ol className="mt-2 list-decimal space-y-2 ps-5">
            <li>Install FUSE 3 and its development headers. The setup guide lists the packages to install on Debian or Ubuntu.</li>
            <li>From the FreeSync source folder, run <code>make build-linux</code>.</li>
            <li>Stop the current dashboard, run <code>./bin/freesync-linux ui</code>, then try mounting again.</li>
          </ol>
        )}
        {!["darwin", "windows", "linux"].includes(platform ?? "") && (
          <p>See the setup guide for the filesystem driver and FreeSync build for your operating system.</p>
        )}
        <a className="mt-3 inline-block underline" href={FREESYNC_SETUP_GUIDE} target="_blank" rel="noreferrer">FreeSync setup guide</a>
      </AlertDescription>
    </Alert>
  );
}
