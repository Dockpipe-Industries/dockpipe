# Generated from a completed staging release; update through the sync workflow.
cask "dockpipe-desktop-staging" do
  version "0.6.48-staging.49444401046.1.695cb4ed9557"

  on_arm do
    url "https://packages.staging.dockpipe.com/packages/candidates/0.6.48-staging.49444401046.1.695cb4ed9557/dockpipe-desktop_0.6.48_darwin_arm64.zip"
    sha256 "ae98c94481714b1f65cd8906c5ff499487a2b28b0000a1c143c54005dfe30dae"
  end

  on_intel do
    url "https://packages.staging.dockpipe.com/packages/candidates/0.6.48-staging.49444401046.1.695cb4ed9557/dockpipe-desktop_0.6.48_darwin_amd64.zip"
    sha256 "85b593fa640e241f6d6ef855f961579f88d50d6d8a0586eba62cba5200e6a0b6"
  end

  name "Dockpipe Desktop (staging)"
  desc "Desktop launcher and command-line runtime for Dockpipe workflows"
  homepage "https://github.com/Dockpipe-Industries/dockpipe"

  depends_on macos: ">= :ventura"
  depends_on formula: "dockpipe-industries/dockpipe/dockpipe-staging"

  app "DockPipe.app"

  caveats <<~EOS
    This is a staging candidate. Open Dockpipe from Applications.
    The dockpipe command is provided by the dockpipe-staging formula.
    Use this cask or the direct DMG installer, not both.
    Unsigned staging builds have not passed Apple's notarization checks.
  EOS
end
