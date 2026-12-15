class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.792"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.792/netductor-op-darwin-arm64"
      sha256 "4b857dea3d8be7ded9419db72c72013250a9dc53881b421c5446e9ca4f3f615a"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.792/netductor-op-darwin-amd64"
      sha256 "acd860aa032e0ac9554bfed9a6df37a99b9ca6c933d5e2f602c9e0bfb75131fd"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
