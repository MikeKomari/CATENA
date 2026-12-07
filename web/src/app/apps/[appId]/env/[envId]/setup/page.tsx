import { EnvHeader } from "@/components/EnvHeader";
import { SetupSnippet } from "@/components/SetupSnippet";
import { WaitingForFirstEvent } from "@/components/WaitingForFirstEvent";
import { publicApiUrl } from "@/lib/server-config";

export const dynamic = "force-dynamic";

export default async function SetupPage({ params }: { params: Promise<{ appId: string; envId: string }> }) {
  const { appId, envId } = await params;
  return (
    <>
      <EnvHeader appId={appId} envId={envId} current="setup" />
      <div className="stack" style={{ maxWidth: 760 }}>
        <div className="card"><SetupSnippet apiUrl={publicApiUrl()} /></div>
        <WaitingForFirstEvent appId={appId} envId={envId} />
      </div>
    </>
  );
}
