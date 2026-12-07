import { NewAppWizard } from "@/components/NewAppWizard";
import { publicApiUrl } from "@/lib/server-config";

export const dynamic = "force-dynamic";

export default function NewAppPage() {
  return <NewAppWizard apiUrl={publicApiUrl()} />;
}
