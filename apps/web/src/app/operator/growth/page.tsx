import type { Metadata } from "next";
import GrowthEditorialWorkspace from "./workspace";

export const dynamic = "force-dynamic";
export const metadata: Metadata = {
  title: "Growth editorial | Marketplace",
  robots: { index: false, follow: false },
};

export default function GrowthEditorialPage() {
  return <GrowthEditorialWorkspace />;
}
