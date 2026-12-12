# Generated from a completed staging release; update through the sync workflow.
cask "dockpipe-desktop-staging" do
  version "0.6.46-staging.47594050572.1.f71d6eef8b93"

  on_arm do
    url "https://packages.staging.dockpipe.com/packages/candidates/0.6.46-staging.47594050572.1.f71d6eef8b93/dockpipe-desktop_0.6.46_darwin_arm64.zip"
    sha256 "2cd2f5de50fb2b2c9ec1b022e8eb1081afe566f7dc858bc8dccf001b1b14a791"
  end

  on_intel do
    url "https://packages.staging.dockpipe.com/packages/candidates/0.6.46-staging.47594050572.1.f71d6eef8b93/dockpipe-desktop_0.6.46_darwin_amd64.zip"
    sha256 "94ae057a26a61516a3f1fd423fd3046db4dce615bd9cce9be371a803c9263a4c"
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
