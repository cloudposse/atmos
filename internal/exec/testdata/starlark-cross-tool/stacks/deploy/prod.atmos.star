apps = module.load("../catalog/apps.star")
apps.web_app("storefront-prod", cidr="10.40.0.0/16", ami_id="ami-0123456789abcdef0", replicas=4)
